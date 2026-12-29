package main

import (
	"errors"
	"net"
	"net/http"
	"time"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
	"github.com/forgeutah/forge-bbs/internal/web"
)

// newWeb builds the web front end's HTTP server over the store and hub the
// SSH side uses. It does not listen yet.
func newWeb(cfg config, st *store.Store, h *hub.Hub, pv *preview.Service) (*http.Server, error) {
	site, err := web.New(web.Config{
		Dev:          cfg.Dev,
		ProxySecrets: cfg.ProxySecrets,
		SlackTeamID:  cfg.SlackTeamID,
		PublicURL:    cfg.WebURL,
		AuthURL:      cfg.AuthURL,
		SSHHost:      cfg.SSHHost,
		Previews:     pv,
	}, st, h)
	if err != nil {
		return nil, err
	}
	return &http.Server{
		Handler:           site.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No write timeout: /events is a stream that stays open.
	}, nil
}

// serveWeb listens on the configured address and serves until the server is
// closed.
func serveWeb(cfg config, site *http.Server) error {
	ln, err := net.Listen("tcp", cfg.WebAddr)
	if err != nil {
		return err
	}
	log.Info("web front end listening", "addr", ln.Addr().String(), "dev", cfg.Dev)
	if err := site.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
