package sync

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler, locChecker auth.LocationAccessChecker) {
	r.Route("/sync", func(r chi.Router) {
		r.Get("/snapshot", h.Snapshot)
		r.Get("/batches", h.ListBatches)
		r.Get("/batch/{id}", h.GetBatch)

		r.With(auth.RequireLocationAccess(locChecker)).
			Post("/batch", h.EnqueueBatch)
	})
}
