package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ErrBadRepo means a repository wasn't written as owner/name.
var ErrBadRepo = errors.New("not a repository")

// Repository is a repository the installation can read.
type Repository struct {
	FullName      string `json:"fullName"` // owner/name
	DefaultBranch string `json:"defaultBranch"`
	Private       bool   `json:"private"`
}

// Access is how a call reads repositories: through the app's installation,
// or, with no installation, anonymously. An anonymous call reads only public
// repositories, and GitHub allows 60 of them an hour from one address.
type Access struct {
	App          App
	Installation int64 // 0 for an anonymous call
}

// auth is the token a call with a sends, "" for an anonymous one.
func (c *Client) auth(ctx context.Context, a Access) (string, error) {
	if a.Installation == 0 {
		return "", nil
	}
	return c.Token(ctx, a.App, a.Installation)
}

// Commit is a commit as a deploy records it.
type Commit struct {
	SHA     string
	Message string // its first line
}

// Repositories lists every repository the installation can read, by name.
func (c *Client) Repositories(ctx context.Context, app App, installation int64) ([]Repository, error) {
	tok, err := c.Token(ctx, app, installation)
	if err != nil {
		return nil, err
	}
	list := []Repository{}
	for page := 1; ; page++ {
		var out struct {
			TotalCount   int `json:"total_count"`
			Repositories []struct {
				FullName      string `json:"full_name"`
				DefaultBranch string `json:"default_branch"`
				Private       bool   `json:"private"`
			} `json:"repositories"`
		}
		path := fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page)
		if err := c.do(ctx, http.MethodGet, path, tok, &out); err != nil {
			return nil, fmt.Errorf("list the repositories: %w", err)
		}
		for _, r := range out.Repositories {
			list = append(list, Repository{FullName: r.FullName, DefaultBranch: r.DefaultBranch, Private: r.Private})
		}
		if len(out.Repositories) == 0 || len(list) >= out.TotalCount {
			break
		}
	}
	slices.SortFunc(list, func(a, b Repository) int {
		return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName))
	})
	return list, nil
}

// Repo looks up one repository: any public one, or a private one the
// installation can read.
func (c *Client) Repo(ctx context.Context, a Access, repo string) (Repository, error) {
	base, err := repoPath(repo)
	if err != nil {
		return Repository{}, err
	}
	tok, err := c.auth(ctx, a)
	if err != nil {
		return Repository{}, err
	}
	var out struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
	}
	if err := c.do(ctx, http.MethodGet, base, tok, &out); err != nil {
		return Repository{}, fmt.Errorf("look up %s: %w", repo, err)
	}
	return Repository{FullName: out.FullName, DefaultBranch: out.DefaultBranch, Private: out.Private}, nil
}

// maxBranches is how many branches Branches lists at most.
const maxBranches = 1000

// Branches lists the repository's branch names, as GitHub orders them, up to
// maxBranches.
func (c *Client) Branches(ctx context.Context, a Access, repo string) ([]string, error) {
	base, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	tok, err := c.auth(ctx, a)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for page := 1; len(names) < maxBranches; page++ {
		var out []struct {
			Name string `json:"name"`
		}
		path := fmt.Sprintf("%s/branches?per_page=100&page=%d", base, page)
		if err := c.do(ctx, http.MethodGet, path, tok, &out); err != nil {
			return nil, fmt.Errorf("list the branches of %s: %w", repo, err)
		}
		for _, b := range out {
			names = append(names, b.Name)
		}
		if len(out) < 100 {
			break
		}
	}
	return names[:min(len(names), maxBranches)], nil
}

// BranchHead is the newest commit on the branch. A missing branch comes back
// as GitHub's 422, an unreadable repository as its 404.
func (c *Client) BranchHead(ctx context.Context, a Access, repo, branch string) (Commit, error) {
	base, err := repoPath(repo)
	if err != nil {
		return Commit{}, err
	}
	if slices.ContainsFunc(strings.Split(branch, "/"), badSegment) {
		return Commit{}, fmt.Errorf("%w: branch %q", ErrBadRepo, branch)
	}
	tok, err := c.auth(ctx, a)
	if err != nil {
		return Commit{}, err
	}
	var out struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if err := c.do(ctx, http.MethodGet, base+"/commits/"+escapeSegments(branch), tok, &out); err != nil {
		return Commit{}, fmt.Errorf("find the newest commit on %s: %w", branch, err)
	}
	if out.SHA == "" {
		return Commit{}, fmt.Errorf("find the newest commit on %s: GitHub sent no commit", branch)
	}
	message, _, _ := strings.Cut(out.Commit.Message, "\n")
	message = strings.TrimSuffix(message, "\r")
	return Commit{SHA: out.SHA, Message: message}, nil
}

// Tarball downloads the commit as a gzipped tar archive, whose entries sit in
// one top folder. The caller closes it.
func (c *Client) Tarball(ctx context.Context, a Access, repo, sha string) (io.ReadCloser, error) {
	base, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	tok, err := c.auth(ctx, a)
	if err != nil {
		return nil, err
	}
	// A download can outlast the client's timeout; ctx ends it instead. GitHub
	// redirects to a link that carries its own token.
	download := &http.Client{Transport: c.HTTP.Transport}
	res, err := c.send(ctx, download, http.MethodGet, base+"/tarball/"+url.PathEscape(sha), tok)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", repo, err)
	}
	return res.Body, nil
}

// repoPath is the API path of an owner/name repository.
func repoPath(repo string) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || badSegment(owner) || badSegment(name) || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w: %q, write it as owner/name", ErrBadRepo, repo)
	}
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

// badSegment is a path segment that is empty or climbs, which GitHub's API
// would read as another path.
func badSegment(s string) bool { return s == "" || s == "." || s == ".." }

// escapeSegments escapes each part of a slash-separated name, such as the
// branch feature/x, and keeps the slashes.
func escapeSegments(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}
