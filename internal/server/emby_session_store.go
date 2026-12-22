package server

import "mma/internal/sessions"

// embyClientSession / embySessionStore are aliases of internal/sessions types.
type embyClientSession = sessions.ClientSession
type embySessionStore = sessions.Store
