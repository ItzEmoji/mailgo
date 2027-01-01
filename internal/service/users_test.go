package service

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/itzemoji/mailgo/internal/store"
)

const testPassword = "correct horse"

func newService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st, "test.local", false)
}

func setupAdmin(t *testing.T, s *Service) *store.User {
	t.Helper()
	admin, err := s.Setup(t.Context(), "admin", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	return admin
}

func TestPasswordHash(t *testing.T) {
	hash := hashPassword(testPassword)
	if strings.Contains(hash, testPassword) || hash == hashPassword(testPassword) {
		t.Error("hash must be salted and must not contain the password")
	}
	if !verifyPassword(hash, testPassword) {
		t.Error("correct password was refused")
	}
	for _, encoded := range []string{hash[:len(hash)-4], "", "$argon2id$", "plain"} {
		if verifyPassword(encoded, testPassword) {
			t.Errorf("damaged hash %q was accepted", encoded)
		}
	}
	if verifyPassword(hash, "wrong") {
		t.Error("wrong password was accepted")
	}
}

func TestSetupWorksOnceForSimultaneousRequests(t *testing.T) {
	s := newService(t)
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = s.Setup(t.Context(), string(rune('a'+i)), testPassword) })
	}
	wg.Wait()
	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, store.ErrSetupDone) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d setups succeeded, want 1", succeeded)
	}
}

func TestSessions(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	for _, c := range [][2]string{{"admin", "wrong"}, {"nobody", testPassword}} {
		if _, err := s.SignIn(ctx, c[0], c[1]); !errors.Is(err, ErrBadCredentials) {
			t.Errorf("SignIn(%q) error = %v, want ErrBadCredentials", c[0], err)
		}
	}
	token, err := s.SignIn(ctx, "ADMIN", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if user, err := s.SessionUser(ctx, token); err != nil || user.ID != admin.ID {
		t.Fatalf("SessionUser = %v, %v", user, err)
	}
	fresh, err := s.ChangePassword(ctx, admin, testPassword, "another password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("old session after password change: error = %v, want ErrNotFound", err)
	}
	if _, err := s.SessionUser(ctx, fresh); err != nil {
		t.Errorf("new session: %v", err)
	}
	if err := s.SignOut(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, fresh); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session after sign-out: error = %v, want ErrNotFound", err)
	}
}

func TestDisabledUserLosesAccess(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	user, err := s.CreateUser(ctx, admin, "ada", testPassword, store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.SignIn(ctx, "ada", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(ctx, admin, user.ID, "ada", store.RoleUser, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session of disabled user: error = %v, want ErrNotFound", err)
	}
	if _, err := s.SignIn(ctx, "ada", testPassword); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("sign-in of disabled user: error = %v, want ErrBadCredentials", err)
	}
}

func TestLastActiveAdminIsProtected(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	second, err := s.CreateUser(ctx, admin, "second", testPassword, store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	// A disabled admin does not count.
	if err := s.UpdateUser(ctx, admin, second.ID, "second", store.RoleAdmin, true); err != nil {
		t.Fatal(err)
	}
	attempts := map[string]error{
		"delete":  s.DeleteUser(ctx, admin, admin.ID),
		"disable": s.UpdateUser(ctx, admin, admin.ID, "admin", store.RoleAdmin, true),
		"demote":  s.UpdateUser(ctx, admin, admin.ID, "admin", store.RoleUser, false),
	}
	for name, err := range attempts {
		if !errors.Is(err, store.ErrLastAdmin) {
			t.Errorf("%s: error = %v, want ErrLastAdmin", name, err)
		}
	}
	if err := s.UpdateUser(ctx, admin, second.ID, "second", store.RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, second, admin.ID); err != nil {
		t.Errorf("delete an admin while another is active: %v", err)
	}
}

func TestUserManagementNeedsAnAdmin(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	user, err := s.CreateUser(ctx, admin, "ada", testPassword, store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	_, listErr := s.Users(ctx, user)
	_, createErr := s.CreateUser(ctx, user, "eve", testPassword, store.RoleAdmin)
	attempts := map[string]error{
		"list":   listErr,
		"create": createErr,
		"update": s.UpdateUser(ctx, user, user.ID, "ada", store.RoleAdmin, false),
		"reset":  s.ResetPassword(ctx, user, admin.ID, testPassword),
		"delete": s.DeleteUser(ctx, user, admin.ID),
	}
	for name, err := range attempts {
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: error = %v, want ErrForbidden", name, err)
		}
	}
}

func TestInvalidInput(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	tests := []struct {
		name, user, password string
		role                 store.Role
	}{
		{"empty name", "  ", testPassword, store.RoleUser},
		{"control character", "a\nb", testPassword, store.RoleUser},
		{"short password", "ada", "short", store.RoleUser},
		{"unknown role", "ada", testPassword, "owner"},
		{"taken name in other case", "Admin", testPassword, store.RoleUser},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var inputErr InputError
			if _, err := s.CreateUser(ctx, admin, tt.user, tt.password, tt.role); !errors.As(err, &inputErr) {
				t.Errorf("error = %v, want an InputError", err)
			}
		})
	}
}

func TestResetAdminPassword(t *testing.T) {
	s, ctx := newService(t), t.Context()
	setupAdmin(t, s)
	if err := s.ResetAdminPassword(ctx, "admin", "new password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SignIn(ctx, "admin", "new password"); err != nil {
		t.Errorf("sign in with the new password: %v", err)
	}
	var inputErr InputError
	if err := s.ResetAdminPassword(ctx, "nobody", "new password"); !errors.As(err, &inputErr) {
		t.Errorf("error = %v, want an InputError", err)
	}
}
