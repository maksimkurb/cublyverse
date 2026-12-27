package oauthserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/brandpage"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const csrfCookie = "cv_oauth_csrf"

var challengeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)

// authRequest is a parsed authorization request.
type authRequest struct {
	Client      Client
	RedirectURI string
	State       string
	Scope       string
	Challenge   string
	Resource    string
}

// requestError is a request problem that cannot be reported by redirecting to
// the client (the client or its redirect URI is not trusted yet).
type requestError struct{ message string }

func (e requestError) Error() string { return e.message }

// redirectError is an error reported to the client through its redirect URI.
type redirectError struct{ code, description string }

func (e redirectError) Error() string { return e.code + ": " + e.description }

// parseAuthRequest validates the authorization parameters. The first error
// kind is shown on a page, the second goes back to the client.
func (s *Service) parseAuthRequest(r *http.Request, v url.Values) (authRequest, error) {
	client, err := s.loadClient(r.Context(), v.Get("client_id"))
	if err != nil {
		if errors.Is(err, errUnknownClient) {
			return authRequest{}, requestError{"Неизвестное приложение (client_id). Зарегистрируйте клиента заново."}
		}
		return authRequest{}, err
	}
	redirectURI := v.Get("redirect_uri")
	if redirectURI == "" && len(client.RedirectURIs) == 1 {
		redirectURI = client.RedirectURIs[0]
	}
	if redirectURI == "" || !redirectMatches(client.RedirectURIs, redirectURI) {
		return authRequest{}, requestError{"Адрес возврата (redirect_uri) не совпадает с зарегистрированным."}
	}
	req := authRequest{Client: client, RedirectURI: redirectURI, State: v.Get("state"), Scope: v.Get("scope"), Challenge: v.Get("code_challenge")}
	if v.Get("response_type") != "code" {
		return req, redirectError{"unsupported_response_type", "Поддерживается только response_type=code."}
	}
	if !challengeRE.MatchString(req.Challenge) || v.Get("code_challenge_method") != "S256" {
		return req, redirectError{"invalid_request", "Нужен PKCE: code_challenge и code_challenge_method=S256."}
	}
	if resource := v.Get("resource"); resource != "" {
		u, err := url.Parse(resource)
		if err != nil || !strings.HasPrefix(resource, s.cfg.Issuer) || u.RawQuery != "" || u.Fragment != "" {
			return req, redirectError{"invalid_target", "Неизвестный ресурс."}
		}
		if u.Path != ResourcePath || u.Scheme+"://"+u.Host != s.cfg.Issuer {
			return req, redirectError{"invalid_target", "Неизвестный ресурс."}
		}
		req.Resource = s.cfg.Issuer + u.Path
	}
	return req, nil
}

func (s *Service) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	req, err := s.parseAuthRequest(r, q)
	if !s.respondRequestError(w, r, req, err) {
		return
	}

	session, ok := s.identity.ResolveSession(r.Context(), r)
	if !ok || session.IsAPIToken() {
		// Sign in through the regular SSO flow and come back here.
		target := PathAuthorize + "?" + r.URL.RawQuery
		http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape(target), http.StatusFound)
		return
	}
	s.renderConsent(w, r, req, "")
}

// respondRequestError reports a parse error and returns false, or true when the
// request is fine.
func (s *Service) respondRequestError(w http.ResponseWriter, r *http.Request, req authRequest, err error) bool {
	var page requestError
	var redir redirectError
	switch {
	case err == nil:
		return true
	case errors.As(err, &page):
		s.renderPage(w, http.StatusBadRequest, errorPage, consentView{Title: "Запрос отклонён", Message: page.message})
	case errors.As(err, &redir):
		redirectToClient(w, r, req.RedirectURI, url.Values{"error": {redir.code}, "error_description": {redir.description}, "state": {req.State}}, s.cfg.Issuer)
	default:
		s.cfg.Logger.ErrorContext(r.Context(), "oauth authorize failed", "error", err)
		s.renderPage(w, http.StatusInternalServerError, errorPage, consentView{Title: "Ошибка", Message: "Внутренняя ошибка сервера."})
	}
	return false
}

type consentView struct {
	Title, Message string
	Client         string
	RedirectHost   string
	Sections       []consentSection
	CSRF           string
	// Hidden are the original request parameters, replayed by the form.
	Hidden   map[string]string
	CIMD     bool
	ClientID string
}

func (s *Service) renderConsent(w http.ResponseWriter, r *http.Request, req authRequest, message string) {
	csrf, err := randomToken("")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: csrf, Path: PathAuthorize, HttpOnly: true,
		Secure: strings.HasPrefix(s.cfg.Issuer, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
	view := consentView{
		Title: "Доступ приложению", Message: message, Client: req.Client.Name, ClientID: req.Client.ID,
		CIMD: req.Client.CIMD, RedirectHost: redirectHost(req.RedirectURI), Sections: consentSections(offeredScopes(req.Scope)),
		CSRF: csrf,
		Hidden: map[string]string{
			"client_id": req.Client.ID, "redirect_uri": req.RedirectURI, "state": req.State,
			"scope": req.Scope, "code_challenge": req.Challenge, "code_challenge_method": "S256",
			"response_type": "code", "resource": req.Resource,
		},
	}
	status := http.StatusOK
	if message != "" {
		status = http.StatusBadRequest
	}
	s.renderPage(w, status, consentPage, view)
}

func (s *Service) handleAuthorizeDecision(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderPage(w, http.StatusBadRequest, errorPage, consentView{Title: "Ошибка", Message: "Некорректная форма."})
		return
	}
	session, ok := s.identity.ResolveSession(r.Context(), r)
	if !ok || session.IsAPIToken() {
		s.renderPage(w, http.StatusUnauthorized, errorPage, consentView{Title: "Сессия истекла", Message: "Войдите заново и повторите подключение."})
		return
	}
	cookie, err := r.Cookie(csrfCookie)
	form := r.PostForm.Get("csrf")
	if err != nil || form == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(form)) != 1 {
		s.renderPage(w, http.StatusForbidden, errorPage, consentView{Title: "Запрос отклонён", Message: "Не пройдена защита формы (CSRF). Откройте подключение заново."})
		return
	}
	req, err := s.parseAuthRequest(r, r.PostForm)
	if !s.respondRequestError(w, r, req, err) {
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		redirectToClient(w, r, req.RedirectURI, url.Values{"error": {"access_denied"}, "error_description": {"Пользователь отказал в доступе."}, "state": {req.State}}, s.cfg.Issuer)
		return
	}

	scopes, ok := chosenScopes(offeredScopes(req.Scope), r.PostForm)
	if !ok {
		s.renderConsent(w, r, req, "Выберите доступ хотя бы к одному разделу или нажмите «Отказать».")
		return
	}

	code, err := randomToken("")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	family, err := newUUID()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	familyID, _ := workspace.ParseID(family)
	userID, _ := workspace.ParseID(session.PrincipalID)
	if err := s.st.Queries().CreateOAuthCode(r.Context(), db.CreateOAuthCodeParams{
		CodeHash: hashSecret(code), FamilyID: familyID, ClientID: req.Client.ID, UserID: userID,
		Scopes: scopes, Resource: req.Resource, RedirectUri: req.RedirectURI, CodeChallenge: req.Challenge,
		ExpiresAt: s.now().Add(codeTTL),
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Path: PathAuthorize, MaxAge: -1})
	redirectToClient(w, r, req.RedirectURI, url.Values{"code": {code}, "state": {req.State}}, s.cfg.Issuer)
}

// redirectToClient sends the user back to the client. iss (RFC 9207) lets the
// client detect a mix-up between authorization servers.
func redirectToClient(w http.ResponseWriter, r *http.Request, redirectURI string, params url.Values, issuer string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "bad redirect", http.StatusBadRequest)
		return
	}
	q := u.Query()
	for k, vs := range params {
		if len(vs) > 0 && vs[0] != "" {
			q.Set(k, vs[0])
		}
	}
	q.Set("iss", issuer)
	u.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func redirectHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.Host != "" {
		return u.Host
	}
	return u.Scheme + "://"
}

// pkceMatches verifies an S256 code challenge.
func pkceMatches(challenge, verifier string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

// --- pages ---------------------------------------------------------------------

var errorPage = brandpage.Must("oauth-error", `<h1>{{.Title}}</h1>
<p>{{.Message}}</p>`)

var consentPage = brandpage.Must("oauth-consent", `<style>
fieldset{margin-top:0;margin-bottom:1.1rem;padding:0;border:0;min-width:0}
legend{padding:0;font-weight:600}
fieldset p{margin:.1rem 0 0}
.levels{display:flex;gap:4px;margin-top:.5rem;padding:4px;border-radius:14px;background:var(--fill)}
.levels label{position:relative;flex:1;display:flex;align-items:center;justify-content:center;min-height:44px;padding:4px 6px;border-radius:11px;font-size:14px;line-height:1.2;text-align:center;cursor:pointer}
.levels input{position:absolute;inset:0;margin:0;opacity:0;cursor:pointer}
.levels label:has(:checked){background:var(--accent);color:#fff;font-weight:600}
.levels label:has(:focus-visible){outline:3px solid var(--link);outline-offset:2px}
@media(max-width:359px){.levels{flex-direction:column}}
</style>
<h1>Что можно приложению «{{.Client}}»?</h1>
{{if .Message}}<p class="warn" role="alert">{{.Message}}</p>{{end}}
<form method="post" action="/oauth/authorize">
{{range .Sections}}{{$field := .Field}}<fieldset><legend>{{.Title}}</legend>{{if .Note}}<p class="muted">{{.Note}}</p>{{end}}
<div class="levels">{{range $i, $o := .Options}}<label><input type="radio" name="{{$field}}" value="{{$o.Value}}"{{if eq $i 0}} checked{{end}}>{{$o.Label}}</label>{{end}}</div></fieldset>
{{end}}<p class="muted">Доступ действует во всех ваших пространствах. Приложение также увидит ваше имя и e-mail. Отключить его можно в профиле Cublyverse, в «Подключённых приложениях».</p>
<p class="muted">После выбора вы вернётесь на <code>{{.RedirectHost}}</code>.
{{if .CIMD}}Адрес приложения: <code>{{.ClientID}}</code>.{{end}}</p>
{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit" name="decision" value="allow">Подключить</button>
<button type="submit" name="decision" value="deny" class="secondary">Отказать</button>
</form>`)

func (s *Service) renderPage(w http.ResponseWriter, status int, tmpl *template.Template, view consentView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src "+brandpage.FontSource+"; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, view); err != nil {
		s.cfg.Logger.Error("render oauth page", "error", err)
	}
}
