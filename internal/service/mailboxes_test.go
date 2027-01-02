package service

import (
	"errors"
	"testing"

	"github.com/itzemoji/mailgo/internal/store"
)

func createUser(t *testing.T, s *Service, admin *store.User, name string) *store.User {
	t.Helper()
	user, err := s.CreateUser(t.Context(), admin, name, testPassword, store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func createMailbox(t *testing.T, s *Service, owner *store.User, address string) *store.Mailbox {
	t.Helper()
	mailbox, err := s.CreateMailbox(t.Context(), owner, address, "")
	if err != nil {
		t.Fatal(err)
	}
	return mailbox
}

func TestMailboxAddresses(t *testing.T) {
	s := newService(t)
	admin := setupAdmin(t, s)
	for input, want := range map[string]string{
		"orders":              "orders@test.local",
		" Billing@Shop.Test ": "billing@shop.test",
		"a.b+c@localhost":     "a.b+c@localhost",
	} {
		if got := createMailbox(t, s, admin, input); got.Address != want {
			t.Errorf("address for %q = %q, want %q", input, got.Address, want)
		}
	}
	for _, input := range []string{"", "@test.local", "a@", "a b@test.local", "a@b@c", "a..b@test.local", "a@-x.test", "ORDERS@test.local"} {
		var inputErr InputError
		if _, err := s.CreateMailbox(t.Context(), admin, input, ""); !errors.As(err, &inputErr) {
			t.Errorf("CreateMailbox(%q) error = %v, want an InputError", input, err)
		}
	}
}

func TestAppPasswordLogin(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	user := createUser(t, s, admin, "ada")
	orders, other := createMailbox(t, s, user, "orders"), createMailbox(t, s, user, "other")
	password, err := s.CreateAppPassword(ctx, user, orders.ID, "app", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SignInMailbox(ctx, "Orders@test.local", password, ScopeSMTP); err != nil || got.ID != orders.ID {
		t.Fatalf("SignInMailbox = %v, %v", got, err)
	}
	passwords, err := s.AppPasswords(ctx, user, orders.ID)
	if err != nil || len(passwords) != 1 || passwords[0].LastUsed.IsZero() {
		t.Fatalf("AppPasswords = %v, %v, want one with a last use", passwords, err)
	}

	refused := func(name, address, password string, scope Scope) {
		t.Helper()
		if _, err := s.SignInMailbox(ctx, address, password, scope); !errors.Is(err, ErrBadCredentials) {
			t.Errorf("%s: error = %v, want ErrBadCredentials", name, err)
		}
	}
	refused("wrong password", orders.Address, "wrong", ScopeSMTP)
	refused("wrong scope", orders.Address, password, ScopeIMAP)
	refused("other mailbox", other.Address, password, ScopeSMTP)
	refused("account password", orders.Address, testPassword, ScopeSMTP)
	refused("catch-all store", "", password, ScopeSMTP)

	if err := s.UpdateUser(ctx, admin, user.ID, "ada", store.RoleUser, true); err != nil {
		t.Fatal(err)
	}
	refused("disabled owner", orders.Address, password, ScopeSMTP)
	if err := s.UpdateUser(ctx, admin, user.ID, "ada", store.RoleUser, false); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAppPassword(ctx, user, orders.ID, passwords[0].ID); err != nil {
		t.Fatal(err)
	}
	refused("revoked", orders.Address, password, ScopeSMTP)
}

func TestMailboxesOfOthersAreNotReachable(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	owner, eve := createUser(t, s, admin, "ada"), createUser(t, s, admin, "eve")
	target, own := createMailbox(t, s, owner, "orders"), createMailbox(t, s, eve, "eve")
	if _, err := s.CreateAppPassword(ctx, owner, target.ID, "app", true, true); err != nil {
		t.Fatal(err)
	}
	passwords, err := s.AppPasswords(ctx, owner, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []*store.User{eve, admin} {
		_, getErr := s.Mailbox(ctx, actor, target.ID)
		_, listErr := s.AppPasswords(ctx, actor, target.ID)
		_, createErr := s.CreateAppPassword(ctx, actor, target.ID, "x", true, true)
		for name, err := range map[string]error{
			"get": getErr, "list passwords": listErr, "create password": createErr,
			"rename": s.RenameMailbox(ctx, actor, target.ID, "x"),
			"delete": s.DeleteMailbox(ctx, actor, target.ID),
			"revoke": s.RevokeAppPassword(ctx, actor, target.ID, passwords[0].ID),
		} {
			if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("%s as %s: error = %v, want ErrNotFound", name, actor.Name, err)
			}
		}
	}
	// A foreign password ID behind an own mailbox ID must not work either.
	if err := s.RevokeAppPassword(ctx, eve, own.ID, passwords[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("revoke through own mailbox: error = %v, want ErrNotFound", err)
	}
}

func TestDeletedMailboxFreesItsAddress(t *testing.T) {
	s, ctx := newService(t), t.Context()
	admin := setupAdmin(t, s)
	first := createMailbox(t, s, admin, "orders")
	if err := s.DeleteMailbox(ctx, admin, first.ID); err != nil {
		t.Fatal(err)
	}
	if second := createMailbox(t, s, admin, "orders"); second.ID == first.ID {
		t.Error("the ID of a deleted mailbox was used again")
	}
}
