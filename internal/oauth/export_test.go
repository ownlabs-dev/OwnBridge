package oauth

import "context"

// PruneClients runs one cleanup of unused programs (Run does it hourly).
func (s *Server) PruneClients(ctx context.Context) error { return s.pruneClients(ctx) }
