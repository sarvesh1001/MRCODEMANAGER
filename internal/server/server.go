package server

import (
	"net/http"
	"time"
)

// New returns an http.Server with production timeouts. The defaults on
// http.Server are zero (no timeout), which means a slowloris attack holds
// connections forever. These four timeouts are the difference between
// surviving a bad day and going down.
func New(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}
