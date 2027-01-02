package web

import (
	"net/http"

	"github.com/itzemoji/mailgo/internal/store"
	"github.com/itzemoji/mailgo/internal/version"
)

type aboutData struct{ Version, Build, Commit, Date string }

func (s *Server) showAbout(w http.ResponseWriter, _ *http.Request, user *store.User) error {
	return s.render(w, http.StatusOK, "about", view{Title: "About mailgo", User: user,
		Data: aboutData{version.Version, version.Build, version.Commit, version.Date}})
}
