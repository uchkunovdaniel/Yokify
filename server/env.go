package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// envName is what a variable may be called: what a shell accepts.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validEnvNames checks every variable's name. Image deploys, which write no
// .env file, check only this.
func validEnvNames(env map[string]string) error {
	for name := range env {
		if !envName.MatchString(name) {
			return fmt.Errorf("%s isn't a valid variable name", name)
		}
	}
	return nil
}

// validEnv checks every variable's name, and that its value can be written to
// a .env file. The deploys that build call it before anything is saved.
func validEnv(env map[string]string) error {
	if err := validEnvNames(env); err != nil {
		return err
	}
	for name, value := range env {
		if _, ok := dotenvValue(value); !ok {
			return fmt.Errorf("%s's value can't be written to a .env file: it has ', ` and \" in it", name)
		}
	}
	return nil
}

// dotenvValue quotes a value for a .env file, which Vite, SvelteKit and Next
// read with dotenv and then dotenv-expand, so that they read it back unchanged.
//
// dotenv takes single-quoted and backtick-quoted values literally, newlines
// included, and in double quotes it only unescapes \n and \r, not \\ or \".
// So the value is single-quoted, or else backtick-quoted, or else
// double-quoted when that can't change it (no ", and no backslash followed by
// n or r). dotenv-expand would substitute $NAME, so every $ is written as \$,
// which it turns back into $.
//
// It returns false when the value has no safe quoting: it has ', ` and " in it.
func dotenvValue(v string) (string, bool) {
	v = strings.ReplaceAll(v, "$", `\$`)
	switch {
	case !strings.Contains(v, "'"):
		return "'" + v + "'", true
	case !strings.Contains(v, "`"):
		return "`" + v + "`", true
	case !strings.Contains(v, `"`) && !strings.Contains(v, `\n`) && !strings.Contains(v, `\r`):
		return `"` + v + `"`, true
	}
	return "", false
}

// dotenv renders the variables as a .env file, one NAME=value line each,
// sorted by name. The values must have passed validEnv; one that can't be
// written is left out.
func dotenv(env map[string]string) []byte {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if v, ok := dotenvValue(env[name]); ok {
			fmt.Fprintf(&b, "%s=%s\n", name, v)
		}
	}
	return []byte(b.String())
}

// writeEnvFile writes the variables to a new temporary .env file outside any
// build folder, readable only by Yōkify, and returns its path and a function
// that removes it.
func writeEnvFile(env map[string]string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "yokify-env-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, dotenv(env), 0o600); err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

// envKey keys envArg. It is made anew each time Yōkify starts, so a changed
// key only costs one rebuild.
var envKey = newEnvKey()

func newEnvKey() []byte {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // never fails; it crashes the program instead
	return key
}

// envArg is the YOKIFY_ENV build argument for the variables: it changes when
// the .env file does, so a build doesn't reuse layers built with old values
// (the layer cache ignores what a secret holds). The argument shows in the
// image's history, so it is keyed, and can't be checked against guesses.
func envArg(env map[string]string) string {
	mac := hmac.New(sha256.New, envKey)
	mac.Write(dotenv(env))
	return hex.EncodeToString(mac.Sum(nil))
}

// redacted is a copy of the settings with the secret values blanked, for an
// answer.
func (s functionSettings) redacted() functionSettings {
	if len(s.Secrets) == 0 {
		return s
	}
	env := make(map[string]string, len(s.Env))
	for name, value := range s.Env {
		if slices.Contains(s.Secrets, name) {
			value = ""
		}
		env[name] = value
	}
	s.Env = env
	return s
}

// redactJSON blanks the secret values in saved settings. Settings it can't
// read are answered as they are, since they hold no secrets Yōkify wrote.
func redactJSON(raw string) json.RawMessage {
	var s functionSettings
	if err := json.Unmarshal([]byte(raw), &s); err != nil || len(s.Secrets) == 0 {
		return json.RawMessage(raw)
	}
	out, err := json.Marshal(s.redacted())
	if err != nil {
		return json.RawMessage(raw)
	}
	return out
}

// savedEnv is the function's saved variables and secret names, nil when it
// has none or doesn't exist yet.
func (s *Server) savedEnv(ctx context.Context, name string) (map[string]string, []string) {
	fn, err := s.db.GetFunction(ctx, name)
	if err != nil {
		return nil, nil
	}
	var saved functionSettings
	if json.Unmarshal([]byte(fn.Settings), &saved) != nil {
		return nil, nil
	}
	return saved.Env, saved.Secrets
}

// mergeEnv resolves the variables a request sends against the saved ones: a
// null value keeps the saved value, so secrets don't have to be read to keep
// them. A null with no saved value is an error. No variables sent gives nil.
func mergeEnv(saved map[string]string, sent map[string]*string) (map[string]string, error) {
	if sent == nil {
		return nil, nil
	}
	env := make(map[string]string, len(sent))
	for name, value := range sent {
		if value != nil {
			env[name] = *value
			continue
		}
		v, found := saved[name]
		if !found {
			return nil, fmt.Errorf("%s has no saved value", name)
		}
		env[name] = v
	}
	return env, nil
}

// deployEnv is the variables and secret names a deploy of the named function
// uses: the saved ones when the request leaves env out, or else the ones it
// sends, where null keeps a saved value.
func (s *Server) deployEnv(ctx context.Context, name string, sent map[string]*string, secrets []string,
) (map[string]string, []string, error) {
	saved, savedSecrets := s.savedEnv(ctx, name)
	if sent == nil {
		return saved, savedSecrets, nil
	}
	env, err := mergeEnv(saved, sent)
	return env, secrets, err
}

// formEnv reads the optional "env" (a JSON object, where null keeps a saved
// value) and "secrets" (a JSON array of names) form values. No "env" gives
// nil, which keeps the saved ones.
func formEnv(r *http.Request) (map[string]*string, []string, error) {
	raw := r.FormValue("env")
	if raw == "" {
		return nil, nil, nil
	}
	env := map[string]*string{}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, nil, fmt.Errorf("env: %w", err)
	}
	var secrets []string
	if s := r.FormValue("secrets"); s != "" {
		if err := json.Unmarshal([]byte(s), &secrets); err != nil {
			return nil, nil, fmt.Errorf("secrets: %w", err)
		}
	}
	return env, secrets, nil
}

// settingsHash identifies what a build used, so a redeploy can tell whether
// it would change anything.
func settingsHash(s functionSettings) string {
	b, _ := json.Marshal(struct {
		Plan json.RawMessage
		Port int
		Env  map[string]string
	}{s.Plan, s.Port, s.Env})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
