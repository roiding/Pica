package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/source"
)

// Pica's release source is GitHub itself. The API gives the newest
// release and, for every asset, its browser download address, size and
// GitHub-computed SHA-256 digest. The digest is what download checks;
// an old feed that carries a signed checksum list is still verified.
// Where the API is rate limited or unreachable, the release page's
// redirect gives the tag alone. Every channel resolves to the same
// latest release: Pica publishes no separate channel picks.

// releaseRepo is where releases are published.
const releaseRepo = "roiding/Pica"

// feedWait bounds the optional feed used by tests before GitHub is tried.
// A var for tests.
var feedWait = 20 * time.Second

// maxSmall bounds SHA256SUMS and its signature.
const maxSmall = 1 << 20

// fallsBack says whether a failed configured feed goes on to GitHub.
func fallsBack(ctx context.Context) bool {
	return ctx.Err() == nil && Feed() != ""
}

// githubOnly says whether the release is read from GitHub alone.
func githubOnly() bool {
	return Feed() == ""
}

// githubLatest is channel's release as GitHub gives it, verified: the
// newest on every version (""), the pick GitHub keeps on Stable or Daily.
func githubLatest(ctx context.Context, lang, channel string) (*Release, error) {
	tag, notes, page, files, sums, err := githubTag(ctx, "")
	if err != nil {
		return nil, err
	}
	base := fmt.Sprintf("%s/%s/releases/download/%s/", githubWeb, releaseRepo, tag)
	rel := &Release{
		Version: strings.TrimPrefix(tag, "v"),
		Notes:   InLang(notes, lang),
		URL:     page,
		Assets:  map[string]Asset{},
	}
	if parse(rel.Version) == nil {
		return nil, fmt.Errorf("GitHub's release tag %q is no version", tag)
	}
	if sums != nil {
		sig, err := githubFile(ctx, base+"SHA256SUMS.sig", files["SHA256SUMS.sig"].api)
		if err != nil {
			return nil, fmt.Errorf("%s has no signature: %w", tag, err)
		}
		rel.Signed = &Signed{Sums: *sums, Sig: strings.TrimSpace(sig)}
	}
	for name, file := range files {
		if name == "SHA256SUMS" || name == "SHA256SUMS.sig" || file.sha256 == "" {
			continue
		}
		rel.Assets[name] = Asset{URL: file.browser, GitHub: file.browser, API: file.api, Size: file.size, SHA256: file.sha256}
	}
	if len(rel.Assets) == 0 {
		return nil, fmt.Errorf("%s names no installable asset with a GitHub SHA-256 digest", tag)
	}
	if err := rel.verify(); err != nil {
		return nil, err
	}
	return rel, nil
}

type ghFile struct {
	api     string
	browser string
	size    int64
	sha256  string
}

// githubTag is the release's tag, notes, page and the files the API
// lists: want's ("v0.1.5000"), or the newest when want is "". The API is
// asked first; limited or unreachable, want stands as it is, and the
// newest comes from the release page's redirect, the tag alone.
func githubTag(ctx context.Context, want string) (tag, notes, page string, files map[string]ghFile, sums *string, err error) {
	files = map[string]ghFile{}
	which := "latest"
	if want != "" {
		which = "tags/" + url.PathEscape(want)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/repos/%s/releases/%s", githubAPI, releaseRepo, which), nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, aerr := source.Do(client, req)
	if aerr == nil {
		defer res.Body.Close()
		if res.StatusCode == 200 {
			var gh struct {
				Tag    string `json:"tag_name"`
				Body   string `json:"body"`
				Page   string `json:"html_url"`
				Assets []struct {
					Name    string `json:"name"`
					URL     string `json:"url"`
					Browser string `json:"browser_download_url"`
					Size    int64  `json:"size"`
					Digest  string `json:"digest"`
				} `json:"assets"`
			}
			if derr := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&gh); derr == nil && gh.Tag != "" && (want == "" || gh.Tag == want) {
				for _, a := range gh.Assets {
					if strings.HasPrefix(a.URL, githubAPI+"/") {
						files[a.Name] = ghFile{api: a.URL, browser: a.Browser, size: a.Size, sha256: digestSHA256(a.Digest)}
					}
				}
				if _, ok := files["SHA256SUMS"]; ok {
					raw, serr := githubFile(ctx, fmt.Sprintf("%s/%s/releases/download/%s/SHA256SUMS", githubWeb, releaseRepo, gh.Tag), files["SHA256SUMS"].api)
					if serr == nil {
						text := raw
						sums = &text
					}
				}
				return gh.Tag, gh.Body, gh.Page, files, sums, nil
			}
		} else {
			aerr = fmt.Errorf("GitHub's API: %s", res.Status)
		}
	}
	if want != "" {
		// the tag is known: its files are fetched by their github.com
		// address, and their names come from the signed list
		return want, "", fmt.Sprintf("%s/%s/releases/tag/%s", githubWeb, releaseRepo, want), files, nil, nil
	}
	// the release page: /releases/latest redirects to /releases/tag/<tag>
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	pr, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/%s/releases/latest", githubWeb, releaseRepo), nil)
	if err != nil {
		return
	}
	pres, perr := source.Do(&c, pr)
	if perr != nil {
		err = fmt.Errorf("GitHub: %w", errors.Join(aerr, perr))
		return
	}
	defer pres.Body.Close()
	loc, _ := url.Parse(pres.Header.Get("Location"))
	if loc != nil {
		if i := strings.LastIndex(loc.Path, "/releases/tag/"); i >= 0 {
			tag = strings.Trim(loc.Path[i+len("/releases/tag/"):], "/")
		}
	}
	if tag == "" || strings.Contains(tag, "/") {
		tag = ""
		err = fmt.Errorf("GitHub's release page named no release (%s)", pres.Status)
		if aerr != nil {
			err = fmt.Errorf("%w; the API: %v", err, aerr)
		}
		return
	}
	return tag, "", fmt.Sprintf("%s/%s/releases/tag/%s", githubWeb, releaseRepo, tag), files, nil, nil
}

func digestSHA256(digest string) string {
	const prefix = "sha256:"
	sum := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(digest)), prefix)
	if len(sum) != 64 {
		return ""
	}
	for _, c := range sum {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return ""
		}
	}
	return sum
}

// githubFile reads a small release file from its github.com address (the
// mirror the user gave in front of it), else through the API route when
// that is known. Its bytes are trusted for nothing until the signature
// over them is checked.
func githubFile(ctx context.Context, raw, api string) (string, error) {
	return githubSmall(ctx, smallTry{u: mirrored(mirrorOf(ctx), raw)}, smallTry{u: api, accept: "application/octet-stream"})
}

// smallTry is one address githubSmall asks, with the Accept it asks in
// ("" for none).
type smallTry struct{ u, accept string }

// githubSmall reads a small file from the first of tries that gives it;
// an empty address is passed over.
func githubSmall(ctx context.Context, tries ...smallTry) (string, error) {
	var errs []error
	for _, try := range tries {
		if try.u == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, "GET", try.u, nil)
		if err != nil {
			return "", err
		}
		if try.accept != "" {
			req.Header.Set("Accept", try.accept)
		}
		res, err := source.Do(client, req)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, maxSmall+1))
		res.Body.Close()
		switch {
		case res.StatusCode != 200:
			errs = append(errs, fmt.Errorf("%s: %s", hostOf(try.u), res.Status))
		case err != nil:
			errs = append(errs, err)
		case len(b) > maxSmall:
			errs = append(errs, fmt.Errorf("%s: too large", try.u))
		default:
			return string(b), nil
		}
	}
	return "", errors.Join(errs...)
}
