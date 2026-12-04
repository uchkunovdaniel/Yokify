package server

import (
	"strings"
	"sync"
)

// output is anything that collects a deploy's output as it runs.
type output interface {
	Output() string
}

// deployLog collects the output of a deploy that isn't streamed to the
// browser. It is safe to read while the deploy writes to it.
type deployLog struct {
	mu  sync.Mutex
	out strings.Builder
}

// Log adds a line.
func (l *deployLog) Log(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.out.WriteString(line + "\n")
}

// Output returns every line so far.
func (l *deployLog) Output() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.String()
}

// follow lets GetDeployment show a deploy's output while it still runs. The
// database only gets the log when the deploy finishes, and finishDeployment
// stops following it then.
func (s *Server) follow(deployment int64, out output) {
	s.running.Store(deployment, out)
}

// runningOutput is the output so far of a deploy that still runs.
func (s *Server) runningOutput(deployment int64) (string, bool) {
	out, ok := s.running.Load(deployment)
	if !ok {
		return "", false
	}
	return out.(output).Output(), true
}
