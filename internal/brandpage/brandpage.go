// Package brandpage is the shared shell of the few HTML pages the server
// renders itself (sign-in, account linking, OAuth consent). It repeats the
// WebApp gate (web/src/auth/gate.css): a coloured head with Kubi and a white
// sheet, light and dark by the browser setting. Only inline styles, inline SVG
// and the WebApp's own fonts, so a strict CSP needs just FontSource.
package brandpage

import (
	_ "embed" // the picture of Kubi
	"html/template"
)

// FontSource is the CSP font-src of the page: the fonts come from /app/fonts/.
const FontSource = "'self'"

// style uses the colours of web/src/ui/kubi/tokens.css (the default palette).
const style = `
@font-face{font-family:"Golos Text";font-weight:400 900;font-display:swap;src:url("/app/fonts/golos-text-cyrillic-wght-normal.woff2") format("woff2");unicode-range:U+0301,U+0400-045F,U+0490-0491,U+04B0-04B1,U+2116}
@font-face{font-family:"Golos Text";font-weight:400 900;font-display:swap;src:url("/app/fonts/golos-text-latin-wght-normal.woff2") format("woff2");unicode-range:U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD}
@font-face{font-family:"Rubik";font-weight:600 700;font-display:swap;src:url("/app/fonts/rubik-cyrillic-wght.woff2") format("woff2");unicode-range:U+0301,U+0400-045F,U+0490-0491,U+04B0-04B1,U+2116}
@font-face{font-family:"Rubik";font-weight:600 700;font-display:swap;src:url("/app/fonts/rubik-latin-wght.woff2") format("woff2");unicode-range:U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD}
:root{color-scheme:light dark;--head:#bcc6ff;--ink:#14163a;--muted:#585b72;--fill:#f1f2f7;--bg:#fff;--accent:#3242c4;--link:#3242c4;--warn:#9c4508;--warn-bg:#fef3c7}
@media (prefers-color-scheme:dark){:root{--head:#2b3276;--ink:#f2f2f7;--muted:#a8abc0;--fill:#212433;--bg:#13151f;--accent:#5566ee;--link:#a9b4ff;--warn:#ffc07a;--warn-bg:#3a3020}}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;min-height:100dvh;display:flex;flex-direction:column;background:var(--head);color:var(--ink);font:16px/1.45 "Golos Text",system-ui,-apple-system,"Segoe UI",sans-serif;overflow-wrap:anywhere}
.head{flex:1;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:14px;padding:28px 20px}
.head svg{display:block;width:132px;height:auto;overflow:visible}
.head span{font:700 16px "Rubik","Golos Text",system-ui,sans-serif}
main{padding:28px 20px calc(28px + env(safe-area-inset-bottom));border-radius:28px 28px 0 0;background:var(--bg)}
main>*{width:100%;max-width:27.5rem;margin-left:auto;margin-right:auto}
h1{font:700 1.8rem/1.12 "Rubik","Golos Text",system-ui,sans-serif;letter-spacing:-.01em;margin-top:0;margin-bottom:.75rem;text-wrap:balance}
p{margin-top:0;margin-bottom:.75rem}
ul{margin-top:0;margin-bottom:.75rem;padding-left:1.2rem}
li{margin:.3rem 0}
a{color:var(--link)}
.muted{color:var(--muted);font-size:.9rem}
.warn{padding:.7rem .9rem;border-radius:14px;background:var(--warn-bg);color:var(--warn);font-size:.95rem}
form{margin-top:1.25rem;margin-bottom:0}
button,.button{display:flex;align-items:center;justify-content:center;width:100%;min-height:52px;padding:0 1rem;border:0;border-radius:16px;background:var(--accent);color:#fff;font:600 17px "Golos Text",system-ui,sans-serif;text-align:center;text-decoration:none;cursor:pointer}
.secondary{margin-top:.6rem;background:var(--fill);color:var(--ink)}
:focus-visible{outline:3px solid var(--link);outline-offset:2px}
code{padding:.1rem .4rem;border-radius:6px;background:var(--fill);font:500 .9em ui-monospace,"SF Mono",Menlo,Consolas,monospace}
@media (min-width:640px){.head{flex:0 0 38vh}main{flex:1;padding-top:40px}}
`

// kubi is the mascot of the WebApp (web/src/ui/kubi) in its default shape, the
// cat, drawn once as SVG.
//
//go:embed kubi.svg
var kubi string

// Must parses a page. Body is trusted template source of the calling package;
// the page data needs a Title field.
func Must(name, body string) *template.Template {
	return template.Must(template.New(name).Parse(`<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{.Title}} — Cublyverse</title>
<style>` + style + `</style>
</head>
<body>
<div class="head">` + kubi + `<span>cublyverse</span></div>
<main>
` + body + `
</main>
</body>
</html>
`))
}
