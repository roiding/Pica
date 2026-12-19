package gui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebSignInKeepsMount(t *testing.T) {
	t.Setenv("MAGPIE_WEB_URL", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "https://page.example/magpie")
	t.Setenv("LAZYCAT_APP_DOMAIN", "")
	const key = "fixture-key"
	h := webHandler("3430", key, "", nil, http.NotFoundHandler())
	query := url.Values{"k": {key}, "view": {"settings"}}
	r := httptest.NewRequest(http.MethodGet, "/?"+query.Encode(), nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != "/magpie/?view=settings" {
		t.Fatalf("key link: status %d, Location %q", w.Code, got)
	}
	r = httptest.NewRequest(http.MethodGet, "/settings", nil)
	r.Header.Set("Accept", "text/html")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `action="/magpie/_magpie/sign-in"`) {
		t.Fatalf("sign-in form: status %d, missing mounted action", w.Code)
	}
	form := url.Values{"key": {key}, "back": {"/settings"}}
	r = httptest.NewRequest(http.MethodPost, webSignInPath, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != "/magpie/settings" {
		t.Fatalf("key form: status %d, Location %q", w.Code, got)
	}
}
