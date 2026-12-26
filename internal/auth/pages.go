package auth

import (
	"html/template"
	"log/slog"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/brandpage"
)

// appPath is where the WebApp lives; every page links back to it.
const appPath = "/app/"

// pageView is the data the sign-in pages render.
type pageView struct {
	Title        string
	Message      string
	State        string
	Token        string
	Platform     string
	RemoteUserID string
	SSOName      string
}

var (
	errorPage = brandpage.Must("auth", `
    <h1>{{.Title}}</h1>
    <p>{{.Message}}</p>
    <p class="muted">Вернитесь в чат с ботом и нажмите «Войти» ещё раз.</p>
    <a class="button secondary" href="`+appPath+`">Открыть приложение</a>`)

	telegramVerifyPage = brandpage.Must("auth", `
    <h1>Вход в Cublyverse</h1>
    <p>Проверяем, что страница открыта из Telegram от вашего имени.</p>
    <p id="status" role="status">Проверка…</p>
    <p id="fallback" class="muted" hidden>
      Если страница не перенаправилась, <a id="continue" href="#">продолжите вручную</a>.
    </p>
    <script src="https://telegram.org/js/telegram-web-app.js"></script>
    <script>
      (function () {
        var state = "{{.State}}";
        var status = document.getElementById("status");
        var fallback = document.getElementById("fallback");
        var cont = document.getElementById("continue");
        var webApp = window.Telegram && window.Telegram.WebApp;
        if (!webApp || !webApp.initData) {
          status.textContent = "Откройте эту страницу из чата с ботом в Telegram.";
          return;
        }
        if (webApp.ready) { webApp.ready(); }
        if (webApp.expand) { webApp.expand(); }
        fetch("/auth/telegram/verify", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ state: state, init_data: webApp.initData })
        })
          .then(function (response) {
            return response.json().then(function (body) { return { ok: response.ok, body: body }; });
          })
          .then(function (result) {
            if (result.ok && result.body.redirect_url) {
              window.location.assign(result.body.redirect_url);
              return;
            }
            status.textContent = (result.body && result.body.message) || "Не удалось подтвердить вход.";
          })
          .catch(function () {
            status.textContent = "Ошибка сети. Попробуйте ещё раз.";
          });
      })();
    </script>`)

	confirmPage = brandpage.Must("auth", `
    <h1>Привязка аккаунта</h1>
    <p>Привязать аккаунт <strong>{{.Platform}}</strong>
       <code>{{.RemoteUserID}}</code> к SSO-аккаунту <strong>{{.SSOName}}</strong>?</p>
    <p class="muted">После подтверждения этот мессенджер будет работать от имени
       этого SSO-аккаунта. Ссылка одноразовая и действует 10 минут.</p>
    <form method="post" action="/auth/confirm">
      <input type="hidden" name="state" value="{{.State}}">
      <input type="hidden" name="token" value="{{.Token}}">
      <button type="submit">Привязать</button>
    </form>
    <a class="button secondary" href="`+appPath+`">Отмена</a>`)

	linkedPage = brandpage.Must("auth", `
    <h1>Аккаунт привязан</h1>
    <p>Аккаунт <strong>{{.Platform}}</strong> <code>{{.RemoteUserID}}</code>
       привязан к SSO-аккаунту <strong>{{.SSOName}}</strong>.</p>
    <p class="muted">Мы отправили подтверждение в чат. Дальше можно пользоваться
       приложением.</p>
    <a class="button" href="`+appPath+`">Открыть приложение</a>`)
)

// renderPage writes an HTML page. Sign-in pages must never be cached and must
// not leak the state token through the Referer header when the browser follows
// the redirect to the identity provider.
func (s *Service) renderPage(w http.ResponseWriter, status int, tmpl *template.Template, view pageView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, view); err != nil {
		s.logger.Error("render auth page failed", slog.String("error", err.Error()))
	}
}

// renderError shows a user facing message with the app link.
func (s *Service) renderError(w http.ResponseWriter, status int, title, message string) {
	s.renderPage(w, status, errorPage, pageView{Title: title, Message: message})
}

// platformLabel is the Russian name of a messenger platform.
func platformLabel(platform string) string {
	switch platform {
	case "telegram":
		return "Telegram"
	case "matrix":
		return "Matrix"
	default:
		return platform
	}
}
