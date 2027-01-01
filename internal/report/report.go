// Package report renders subdomain discovery results as a self-contained HTML page.
package report

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"os"
)

// Subdomain is a single discovered subdomain with its resolved IPs and sources.
type Subdomain struct {
	Name    string
	IPs     []string
	Sources []string
}

// Page is the data rendered into the HTML report.
type Page struct {
	Domain     string
	Subdomains []Subdomain
}

const pageHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>subatlas · {{.Domain}}</title>
<style>
:root {
  color-scheme: light dark;
  --bg: #f6f7f9;
  --fg: #16181d;
  --muted: #565b66;
  --card: #ffffff;
  --border: #c9ced8;
  --accent: #174ea6;
  --focus: #b45309;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #121418;
    --fg: #f1f3f6;
    --muted: #b4bac6;
    --card: #1c2027;
    --border: #3a4150;
    --accent: #8ab4f8;
    --focus: #fbbf24;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  padding: 2rem 1.25rem;
  background: var(--bg);
  color: var(--fg);
  font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
  line-height: 1.5;
}
header { max-width: 72rem; margin: 0 auto 1.5rem; }
h1 {
  margin: 0 0 0.25rem;
  font-size: clamp(1.5rem, 1rem + 2vw, 2.25rem);
  overflow-wrap: anywhere;
}
.count { margin: 0; color: var(--muted); }
.grid {
  list-style: none;
  margin: 0 auto;
  padding: 0;
  max-width: 72rem;
  display: grid;
  gap: 1rem;
  grid-template-columns: repeat(auto-fill,minmax(17rem, 1fr));
}
.grid > li { display: flex; }
.card-surface {
  display: flex;
  flex-direction: column;
  width: 100%;
  border: 1px solid var(--border);
  border-radius: 0.75rem;
  background: var(--card);
}
.card-surface:hover { border-color: var(--accent); }
.card {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  flex: 1;
  padding: 1rem 1rem 0.75rem;
  color: inherit;
  text-decoration: none;
  overflow-wrap: anywhere;
}
.card:hover .name { text-decoration: underline; }
.card:focus-visible { outline: 3px solid var(--focus); outline-offset: 2px; }
.copy-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
  padding: 0 1rem 1rem;
}
.copy-button {
  font: inherit;
  font-size: 0.75rem;
  font-weight: 700;
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--border);
  border-radius: 0.4rem;
  background: var(--bg);
  color: var(--fg);
  cursor: pointer;
  overflow-wrap: anywhere;
  text-align: left;
}
.copy-button:hover { border-color: var(--accent); }
.copy-button:focus-visible { outline: 3px solid var(--focus); outline-offset: 2px; }
.copy-button.copied { border-color: var(--accent); color: var(--accent); }
.name { font-weight: 700; font-size: 1.05rem; }
.label {
  font-size: 0.75rem;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--muted);
}
.ips {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
}
.ips li {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.875rem;
  padding: 0.1rem 0.4rem;
  border: 1px solid var(--border);
  border-radius: 0.35rem;
}
.empty { margin: 0; color: var(--muted); font-style: italic; }
.sources { margin: 0; }
.credit {
  max-width: 72rem;
  margin: 1.5rem auto 0;
  display: flex;
  justify-content: center;
}
.credit-button {
  display: inline-block;
  padding: 0.55rem 1rem;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--card);
  color: var(--accent);
  font-weight: 700;
  text-decoration: none;
}
.credit-button:hover { border-color: var(--accent); text-decoration: underline; }
.credit-button:focus-visible { outline: 3px solid var(--focus); outline-offset: 2px; }
</style>
</head>
<body>
<header>
<h1>{{.Domain}}</h1>
<p class="count">{{len .Subdomains}}{{if eq (len .Subdomains) 1}} subdomain{{else}} subdomains{{end}}</p>
</header>
<main>
<ul class="grid">
{{range .Subdomains}}
<li>
<div class="card-surface">
<a class="card" href="https://{{.Name}}" target="_blank" rel="noopener noreferrer">
<span class="name">{{.Name}}</span>
<span class="label">IPs</span>
{{if .IPs}}
<ul class="ips">
{{range .IPs}}<li>{{.}}</li>{{end}}
</ul>
{{else}}
<p class="empty">No DNS resolution</p>
{{end}}
<span class="label">Sources</span>
{{if .Sources}}
<span class="sources">{{range $i, $source := .Sources}}{{if $i}} · {{end}}{{$source}}{{end}}</span>
{{else}}
<span class="empty">—</span>
{{end}}
</a>
<div class="copy-actions">
<button type="button" class="copy-button" data-copy="{{.Name}}" aria-label="Copy subdomain {{.Name}}">Copy subdomain</button>
{{range .IPs}}<button type="button" class="copy-button" data-copy="{{.}}" aria-label="Copy IP {{.}}">Copy {{.}}</button>{{end}}
</div>
</div>
</li>
{{end}}
</ul>
</main>
<footer class="credit">
<a class="credit-button" href="https://github.com/raulmoracode/subatlas" target="_blank" rel="noopener noreferrer">subatlas by raulmoracode</a>
</footer>
<script>
(function () {
  function fallbackCopy(text) {
    var area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.top = "-1000px";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    var ok = false;
    try {
      ok = document.execCommand("copy");
    } catch (err) {
      ok = false;
    }
    document.body.removeChild(area);
    return ok;
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).then(function () {
        return true;
      }, function () {
        return fallbackCopy(text);
      });
    }
    return Promise.resolve(fallbackCopy(text));
  }

  document.addEventListener("click", function (event) {
    var target = event.target;
    if (!target || typeof target.closest !== "function") {
      return;
    }
    var button = target.closest("[data-copy]");
    if (!button) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    var text = button.getAttribute("data-copy") || "";
    if (!button.getAttribute("data-label")) {
      button.setAttribute("data-label", button.textContent);
    }
    var original = button.getAttribute("data-label");
    copyText(text).then(function (ok) {
      button.textContent = ok ? "Copied" : "Copy failed";
      button.classList.toggle("copied", ok);
      clearTimeout(button._copyTimer);
      button._copyTimer = setTimeout(function () {
        button.textContent = original;
        button.classList.remove("copied");
      }, 1200);
    });
  });
})();
</script>
</body>
</html>
`

var pageTemplate = template.Must(template.New("report").Parse(pageHTML))

// Render writes a self-contained HTML document with embedded CSS and inline
// JavaScript for clipboard actions, no external resources. Every field is
// escaped by html/template.
func Render(w io.Writer, page Page) error {
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, page); err != nil {
		return fmt.Errorf("render report: %w", err)
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

// WriteFile renders the report to path with mode 0644, truncating any existing file.
func WriteFile(path string, page Page) error {
	var buf bytes.Buffer
	if err := Render(&buf, page); err != nil {
		return fmt.Errorf("write report file %q: %w", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write report file %q: %w", path, err)
	}
	return nil
}
