package gui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// Discover's likes are local only: the plugins liked on this computer,
// kept in settings' folder. There is no official user count or like count.

var (
	pluginPublic = plugin.Public
)

func likedPath() string { return filepath.Join(settings.Dir(), "plugin-likes.json") }

// liked is the plugins liked on this computer; none when the file can't be
// read, which only leaves the hearts empty.
func liked() []string {
	var l []string
	if b, err := os.ReadFile(likedPath()); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	if l == nil {
		l = []string{}
	}
	return l
}

func saveLiked(l []string) error {
	b, _ := json.Marshal(l)
	if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
		return err
	}
	tmp := likedPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, likedPath())
}

func pluginCountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/counts", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, map[string]any{
			"plugins": map[string]any{},
			"servers": map[string]any{},
			"liked":   liked(),
		})
	})
	// a like, or taking one back: only a plugin installed here, which
	// Discover lists, can be liked
	mux.HandleFunc("POST /api/plugins/like", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
			On   bool   `json:"on"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil || in.Name == "" {
			fail(rw, errors.New("which plugin?"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if in.On && !slices.Contains(pluginPublic(ctx), in.Name) {
			fail(rw, errors.New("only a plugin installed here can be liked"))
			return
		}
		l := slices.DeleteFunc(liked(), func(x string) bool { return x == in.Name })
		if in.On {
			l = append(l, in.Name)
		}
		if err := saveLiked(l); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]any{"likes": len(l), "liked": l})
	})
}
