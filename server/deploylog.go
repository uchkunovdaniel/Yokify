package server

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// errCanceled is how a deploy ends when someone cancels it.
var errCanceled = errors.New("the deploy was canceled")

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

// runningDeploy is a deploy that still runs.
type runningDeploy struct {
	out    output
	cancel context.CancelCauseFunc
}

// follow lets GetDeployment show a deploy's output while it still runs, and
// CancelDeployment stop it. The database only gets the log when the deploy
// finishes, and finishDeployment stops following it then. The deploy runs on
// the context it returns: that one goes on if the browser leaves, such as on
// a reload, and ends only when the deploy is canceled.
func (s *Server) follow(ctx context.Context, deployment int64, out output) context.Context {
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	s.running.Store(deployment, runningDeploy{out: out, cancel: cancel})
	return ctx
}

// runningOutput is the output so far of a deploy that still runs.
func (s *Server) runningOutput(deployment int64) (string, bool) {
	d, ok := s.running.Load(deployment)
	if !ok {
		return "", false
	}
	return d.(runningDeploy).out.Output(), true
}

// cancelDeploy stops a deploy that still runs. It reports false when the
// deploy isn't running.
func (s *Server) cancelDeploy(deployment int64) bool {
	d, ok := s.running.Load(deployment)
	if ok {
		d.(runningDeploy).cancel(errCanceled)
	}
	return ok
}

// deployError is how a deploy on ctx ended: errCanceled when it failed
// because it was canceled, whatever error the cancel caused on the way.
func deployError(ctx context.Context, err error) error {
	if err != nil && errors.Is(context.Cause(ctx), errCanceled) {
		return errCanceled
	}
	return err
}
