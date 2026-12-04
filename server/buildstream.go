package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

// buildEvent is one line of the build route's NDJSON response.
type buildEvent struct {
	Log   string `json:"log,omitempty"`   // one line of build output
	ID    string `json:"id,omitempty"`    // the started container, sent last on success
	Error string `json:"error,omitempty"` // why it failed, sent last on failure
}

// buildStream sends build output to the client while the build runs,
// one {"log": "..."} per line, then a final {"id": "..."} or {"error": "..."}.
// It is an io.Writer, so it can be given to the build as its output.
type buildStream struct {
	mu   sync.Mutex
	rc   *http.ResponseController
	enc  *json.Encoder
	rest []byte          // the start of a line whose newline hasn't arrived yet
	out  strings.Builder // every line sent, kept as the deployment's log
}

func newBuildStream(w http.ResponseWriter) *buildStream {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // keep "-->" readable in the build output
	return &buildStream{rc: http.NewResponseController(w), enc: enc}
}

func (s *buildStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest = append(s.rest, p...)
	for {
		line, rest, ok := bytes.Cut(s.rest, []byte("\n"))
		if !ok {
			break
		}
		s.line(string(line))
		s.rest = rest
	}
	// Never fail the build because the browser went away: the deploy
	// finishes anyway and its log is kept with the deployment.
	return len(p), nil
}

// Log sends a line of Yōkify's own between the build's lines.
func (s *buildStream) Log(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushRest()
	s.line(line)
}

// Finish sends what's left of the output and the result.
func (s *buildStream) Finish(res types.ContainerCreateResponse, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushRest()
	if err != nil {
		s.out.WriteString(err.Error() + "\n")
		s.send(buildEvent{Error: err.Error()})
		return
	}
	s.send(buildEvent{ID: res.ID})
}

// flushRest sends a line the build left without a newline.
func (s *buildStream) flushRest() {
	if len(s.rest) > 0 {
		s.line(string(s.rest))
		s.rest = nil
	}
}

// Output returns every line sent so far, the error included.
func (s *buildStream) Output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

// line sends one line of output and keeps it for Output.
func (s *buildStream) line(text string) {
	s.out.WriteString(text + "\n")
	s.send(buildEvent{Log: text})
}

func (s *buildStream) send(e buildEvent) {
	_ = s.enc.Encode(e)
	_ = s.rc.Flush()
}
