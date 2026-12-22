package server

import (
	"net/http"

	"mma/internal/httpapi"
	"mma/internal/logging"
)

func setupLogging() { logging.Setup() }

// writeErr is the single error envelope: {"ok":false,"error":"..."}.
// The string error field is kept for existing web clients.
func writeErr(w http.ResponseWriter, code int, msg any) {
	httpapi.WriteErr(w, code, msg)
}
