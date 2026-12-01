package server

import "time"

// SetPublishBackoff shortens the wait between tries at opening a pull
// request, for tests. Call it before Run.
func SetPublishBackoff(s *Server, d time.Duration) { s.publishBackoff = d }
