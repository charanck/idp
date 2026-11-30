package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"golang.org/x/oauth2"

	authmodel "controlplane/internal/model/auth"
	"controlplane/internal/security"
	"controlplane/internal/session"
	"controlplane/web"
)

func TestOAuthLoginHandler_UnknownProviderReturns404(t *testing.T) {
	store := newSessionStore(t)
	flow := &fakeOAuthFlow{}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := uuid.New().String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/login/"+id+"/",
		map[string]string{"id": id}, nil, nil, h.Login)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestOAuthLoginHandler_RedirectsToAuthorizationURL(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	flow := &fakeOAuthFlow{activeProvider: provider, authURL: "https://provider.example/authorize", state: "abc123"}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/login/"+id+"/",
		map[string]string{"id": id}, nil, nil, h.Login)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != flow.authURL {
		t.Fatalf("Location = %q, want %q", got, flow.authURL)
	}
}

func TestOAuthCallbackHandler_UnknownProviderReturns404(t *testing.T) {
	store := newSessionStore(t)
	flow := &fakeOAuthFlow{}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := uuid.New().String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/callback/"+id+"/",
		map[string]string{"id": id}, nil, nil, h.Callback)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestOAuthCallbackHandler_ProviderErrorRedirectsToLogin(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	flow := &fakeOAuthFlow{provider: provider}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/callback/"+id+"/?error=access_denied",
		map[string]string{"id": id}, nil, nil, h.Callback)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/login/" {
		t.Fatalf("Location = %q, want /login/", got)
	}
}

func TestOAuthCallbackHandler_MissingCodeRedirectsToLogin(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	flow := &fakeOAuthFlow{provider: provider}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/callback/"+id+"/",
		map[string]string{"id": id}, nil, nil, h.Callback)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/login/" {
		t.Fatalf("Location = %q, want /login/", got)
	}
}

// TestOAuthCallbackHandler_ForcePasswordResetRedirectsToPasswordChange pins
// down that an admin-forced reset still routes an OAuth login through
// /password/change/. A freshly SSO-provisioned user is no longer forced; see
// TestOAuthCallbackHandler_NewSSOUserIsNotSentToPasswordChange.
func TestOAuthCallbackHandler_ForcePasswordResetRedirectsToPasswordChange(t *testing.T) {
	store := newSessionStore(t)
	hashed, err := security.HashPassword("s3cret-Passw0rd!")
	if err != nil {
		t.Fatal(err)
	}
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	user := &authmodel.User{ID: uuid.New(), Email: "new@example.com", IsActive: true, ForcePasswordReset: true, Password: hashed}
	flow := &fakeOAuthFlow{provider: provider, activeProvider: provider, token: &oauth2.Token{AccessToken: "tok"}, userInfo: map[string]any{}, user: user}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback/"+id+"/?code=abc&state=abc123", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(id)

	handler := store.Middleware()(func(c echo.Context) error {
		session.FromContext(c).Set("oauth_state_"+id, "abc123")
		return h.Callback(c)
	})
	if err := handler(c); err != nil {
		e.HTTPErrorHandler(err, c)
	}

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/password/change/" {
		t.Fatalf("Location = %q, want /password/change/", got)
	}
}

// A new SSO user (unusable password, not force-reset) lands on the normal
// post-login page; a password is only requested later, on secret reveal.
func TestOAuthCallbackHandler_NewSSOUserIsNotSentToPasswordChange(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	user := &authmodel.User{ID: uuid.New(), Email: "new@example.com", IsActive: true, Password: security.UnusablePassword}
	flow := &fakeOAuthFlow{provider: provider, activeProvider: provider, token: &oauth2.Token{AccessToken: "tok"}, userInfo: map[string]any{}, user: user}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback/"+id+"/?code=abc&state=abc123", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(id)

	handler := store.Middleware()(func(c echo.Context) error {
		session.FromContext(c).Set("oauth_state_"+id, "abc123")
		return h.Callback(c)
	})
	if err := handler(c); err != nil {
		e.HTTPErrorHandler(err, c)
	}

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got == "/password/change/" {
		t.Fatalf("new SSO user must not be redirected to %s", got)
	}
}

func TestOAuthCallbackHandler_StateMismatchRedirectsToLogin(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	flow := &fakeOAuthFlow{provider: provider}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	rec := callHandlerWithParams(t, store, http.MethodGet, "/oauth/callback/"+id+"/?code=abc&state=unexpected",
		map[string]string{"id": id}, nil, nil, h.Callback)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/login/" {
		t.Fatalf("Location = %q, want /login/", got)
	}
}

// A legacy SSO-provisioned user (unusable password, stale force flag) must be
// sent back to the SP's authorize URL, not the password-change page.
func TestOAuthCallbackHandler_LegacyForcedSSOUserResumesNext(t *testing.T) {
	store := newSessionStore(t)
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	user := &authmodel.User{ID: uuid.New(), Email: "legacy@example.com", IsActive: true, ForcePasswordReset: true, Password: security.UnusablePassword}
	flow := &fakeOAuthFlow{provider: provider, activeProvider: provider, token: &oauth2.Token{AccessToken: "tok"}, userInfo: map[string]any{}, user: user}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	const next = "/oauth2/authorize?client_id=x&state=s"
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback/"+id+"/?code=abc&state=abc123", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(id)

	handler := store.Middleware()(func(c echo.Context) error {
		session.FromContext(c).Set("oauth_state_"+id, "abc123")
		session.FromContext(c).Set("oauth_next_"+id, next)
		return h.Callback(c)
	})
	if err := handler(c); err != nil {
		e.HTTPErrorHandler(err, c)
	}
	if got := rec.Header().Get("Location"); got != next {
		t.Fatalf("Location = %q, want %q", got, next)
	}
}

// A genuinely forced reset still goes to /password/change/, carrying next.
func TestOAuthCallbackHandler_ForcedResetCarriesNext(t *testing.T) {
	store := newSessionStore(t)
	hashed, err := security.HashPassword("s3cret-Passw0rd!")
	if err != nil {
		t.Fatal(err)
	}
	provider := &authmodel.OAuthProvider{ID: uuid.New(), Name: "Google"}
	user := &authmodel.User{ID: uuid.New(), Email: "u@example.com", IsActive: true, ForcePasswordReset: true, Password: hashed}
	flow := &fakeOAuthFlow{provider: provider, activeProvider: provider, token: &oauth2.Token{AccessToken: "tok"}, userInfo: map[string]any{}, user: user}
	h := web.NewOAuthLoginHandler(flow, newFakeAuthStore(), &fakeActivityRecorder{}, "")

	id := provider.ID.String()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback/"+id+"/?code=abc&state=abc123", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(id)

	handler := store.Middleware()(func(c echo.Context) error {
		session.FromContext(c).Set("oauth_state_"+id, "abc123")
		session.FromContext(c).Set("oauth_next_"+id, "/oauth2/authorize?client_id=x")
		return h.Callback(c)
	})
	if err := handler(c); err != nil {
		e.HTTPErrorHandler(err, c)
	}
	want := "/password/change/?next=%2Foauth2%2Fauthorize%3Fclient_id%3Dx"
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}
