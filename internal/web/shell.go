package web

import (
	"bytes"
	"html/template"
)

const shellSource = `<!doctype html>
<html lang="en" data-type="software" data-radius="sharp" data-buttons="pill" data-motion{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
    <title>{{.Title}}</title>
    <meta name="description" content="{{.Description}}">
    <meta property="og:type" content="{{if eq .Kind "home"}}website{{else}}article{{end}}">
    <meta property="og:title" content="{{.Title}}">
    <meta property="og:description" content="{{.Description}}">
    <meta property="og:image" content="{{.OGImage}}">
    <meta property="og:image:width" content="1200">
    <meta property="og:image:height" content="630">
    {{if .OGURL}}<meta property="og:url" content="{{.OGURL}}">
    {{end}}<meta name="twitter:card" content="summary_large_image">
    <link rel="icon" href="{{.Site.Path}}favicon.svg" type="image/svg+xml">
    {{if eq .Theme "dark"}}<meta name="theme-color" content="#141618">{{else if eq .Theme "light"}}<meta name="theme-color" content="#ffffff">{{else}}<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#141618" media="(prefers-color-scheme: dark)">{{end}}
    <meta name="site-kind" content="software">
    <meta name="page-type" content="software">
    <link rel="stylesheet" href="{{.Site.Path}}assets/system.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/ui/cards.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/motion/motion.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/backgrounds/backgrounds.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/layout/layout.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/icons/icon.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/app/palette.css">
    <link rel="stylesheet" href="{{.Site.Path}}assets/ui/base.css">
    {{if .EntryCSS}}<link rel="stylesheet" href="{{.Site.Path}}{{.EntryCSS}}">
    {{end}}<link rel="modulepreload" href="{{.Site.Path}}assets/moments/moments.js">
    <link rel="modulepreload" href="{{.Site.Path}}assets/moments/lib.js">
    <link rel="modulepreload" href="{{.Site.Path}}assets/moments/pinned-chapters/moment.js">
    <script src="{{.Site.Path}}assets/app/boot.js"></script>
    <script src="{{.Site.Path}}assets/backgrounds/backgrounds.js"></script>
  </head>
  <body>
    <div id="root"></div>
    <noscript>
      <header class="nav">
        <div class="wrap nav__bar">
          <a class="nav__logo" href="{{.Site.Path}}"><span class="mark" data-mark="dots" aria-hidden="true"></span>{{.Site.Name}}</a>
          <nav class="nav__links" aria-label="Main">
            {{range .Site.Nav}}<a class="nav__link" href="{{.Href}}">{{.Label}}</a>{{end}}
          </nav>
        </div>
      </header>
      {{if eq .Kind "home"}}
      <main class="tool">
        <div class="wrap narrow">
          <h1>{{.Site.Name}}</h1>
          {{/* Without the app there is no drop target and no link copied to the clipboard: the form's own way in, and the page it leads to. */}}
          <p class="t-lead">Choose a file to upload. When it has uploaded, its page opens with the link. Up to {{.MaxSizeHuman}} each, removed when its time is up.</p>
          {{/* No API key field: an instance that takes keys only as a header sends this page to the API page, so this form is only reached where no key is needed (or where HTTP Basic asks for it). */}}
          <form method="post" action="{{.Site.Path}}upload" enctype="multipart/form-data" class="form">
            <div class="field field--full"><label for="noscript-file">File</label><input id="noscript-file" type="file" name="file" required></div>
            <div class="field"><label for="noscript-expires">File expiry</label><select id="noscript-expires" name="expires">{{range .Site.Expiry}}<option value="{{.Seconds}}"{{if .Default}} selected{{end}}>{{.Label}}</option>{{end}}</select></div>
            {{if not .Site.ForceRandom}}<div class="field field--row"><label for="noscript-randomize">Random filename</label><input id="noscript-randomize" type="checkbox" name="randomize" value="true" checked></div>
            {{end}}<div class="field"><label for="noscript-access-key">Access password</label><input id="noscript-access-key" type="password" name="access_key" autocomplete="off" minlength="8"><span class="field__hint">At least 8 characters. Limits who can open the file; it does not encrypt it.</span></div>
            <div class="btn-row"><button type="submit" class="btn btn--primary">Upload</button></div>
          </form>
        </div>
      </main>
      {{else if eq .Kind "paste"}}
      <main class="tool">
        <div class="wrap narrow">
          <h1>Write a paste</h1>
          <p class="t-lead">Text with its own link, {{.MaxSizeHuman}} at most, removed when its time is up.</p>
          {{template "paste-form" .}}
        </div>
      </main>
      {{else if eq .Kind "file"}}{{with .Page}}{{with .File}}
      <main class="tool">
        <div class="wrap narrow">
          <header class="file-head">
            <h1 class="file-name">{{.Name}}</h1>
            <p class="file-meta">
              <span>{{.SizeHuman}}</span>
              <span>{{.MimeType}}</span>
              {{if .ExpiryUnix}}<span>Expires {{.ExpiryHuman}}</span>{{else}}<span>Never expires</span>{{end}}
              <span>SHA-256 <code class="mono">{{.Sha256}}</code></span>
            </p>
            <div class="btn-row">
              <a class="btn btn--primary" href="{{.DirectURL}}" download="{{.Name}}">Download</a>
              <a class="btn btn--secondary" href="{{.TorrentURL}}" download>Torrent</a>
            </div>
          </header>
          {{if eq .Kind "image"}}<div class="viewer viewer--media"><a href="{{.DirectURL}}" download="{{.Name}}"><img src="{{.DirectURL}}" alt="{{.Name}}"></a></div>
          {{else if eq .Kind "video"}}<div class="viewer viewer--media"><video src="{{.DirectURL}}" controls preload="metadata"></video></div>
          {{else if eq .Kind "audio"}}<div class="viewer viewer--audio"><audio src="{{.DirectURL}}" controls preload="metadata"></audio></div>
          {{else if eq .Kind "pdf"}}<div class="viewer viewer--document"><object data="{{.DirectURL}}" type="application/pdf"><p>Your browser cannot show the PDF inside the page. <a href="{{.DirectURL}}" download="{{.Name}}">Download it</a>.</p></object></div>
          {{else if eq .Kind "markdown"}}<article class="prose">{{.ContentHTML}}</article>
          {{else if eq .Kind "text"}}<div class="viewer viewer--text"><pre class="viewer__code is-wrap" tabindex="0"><code>{{.Content}}</code></pre></div>
          {{else if eq .Kind "story"}}<pre class="story" tabindex="0">{{range .Lines}}<span{{if hasPrefix . ">"}} class="story__quote"{{end}}>{{.}}</span>{{"\n"}}{{end}}</pre>
          {{else}}<div class="viewer viewer--download"><p class="t-lead">The browser cannot show this file inside a page.</p><a class="btn btn--primary" href="{{.DirectURL}}" download="{{.Name}}">Download {{.Name}}</a></div>
          {{end}}
          {{if .ArchiveFiles}}<h2>Inside the archive</h2><ol class="archive">{{range .ArchiveFiles}}<li class="mono">{{.}}</li>{{end}}</ol>
          {{end}}{{if or (eq .Kind "text") (eq .Kind "story")}}
          <h2>Save a new copy</h2>
          {{/* A copy of a protected file is protected too: its password is written again before the copy can be saved, so no copy loses its protection by oversight. */}}
          <form method="post" action="{{$.Site.Path}}upload" class="form">
            {{if not $.Site.ForceRandom}}<div class="field"><label for="file-name">Name</label><input id="file-name" name="filename" autocomplete="off" spellcheck="false"><span class="field__hint">Leave it empty for a random name.</span></div>
            {{end}}<div class="field"><label for="file-extension">Type</label><input id="file-extension" name="extension" value="{{.Extension}}" autocomplete="off" spellcheck="false"><span class="field__hint">Without the dot.</span></div>
            <div class="field"><label for="file-expires">Expires</label><select id="file-expires" name="expires">{{range $.Site.Expiry}}<option value="{{.Seconds}}"{{if .Default}} selected{{end}}>{{.Label}}</option>{{end}}</select></div>
            <div class="field"><label for="file-access-key">Access password</label><input id="file-access-key" name="access_key" type="password" autocomplete="off" minlength="8"{{if .Protected}} required aria-describedby="file-access-key-hint"{{end}}><span class="field__hint"{{if .Protected}} id="file-access-key-hint"{{end}}>{{if .Protected}}This file is protected, so the copy is too: write a password of at least 8 characters for it.{{else}}At least 8 characters. Limits who can open the copy.{{end}}</span></div>
            <div class="field field--full"><label for="file-content">Text</label><textarea id="file-content" name="content" required>{{.Content}}</textarea></div>
            <div class="btn-row"><button type="submit" class="btn btn--primary">Save</button></div>
          </form>
          {{end}}
        </div>
      </main>
      {{end}}{{end}}
      {{else if eq .Kind "access"}}{{with .Page}}
      <main class="tool">
        <div class="wrap narrow">
          <div class="card access">
            <h1 class="t-h3">{{.Name}} needs a password</h1>
            <p>Ask the person who shared the file for its password. The server stores it with the file.</p>
            <form method="post" action="{{.UnlockPath}}" enctype="multipart/form-data">
              <div class="field"><label for="access-key">Password</label><input id="access-key" name="access_key" type="password" autocomplete="off" required{{if .Error}} aria-invalid="true" aria-describedby="access-key-error"{{end}}>{{if .Error}}<span class="field__error" id="access-key-error" role="alert">{{.Error}}</span>{{end}}</div>
              <button type="submit" class="btn btn--primary">Open file</button>
            </form>
          </div>
        </div>
      </main>
      {{end}}
      {{else if eq .Kind "error"}}{{with .Page}}
      <main class="tool">
        <div class="wrap narrow">
          <div class="error">
            <p class="error__code">{{.Status}}</p>
            <h1 class="t-h2">{{.Title}}</h1>
            <p class="t-lead">{{.Message}}</p>
            <div class="btn-row"><a class="btn btn--primary" href="{{$.Site.Path}}">Go to the front page</a></div>
          </div>
        </div>
      </main>
      {{end}}
      {{else if eq .Kind "api"}}
      <main class="tool">
        <div class="wrap narrow">
          <article class="prose">
            <h1>The API</h1>
            <p>To simplify uploading and deleting files, you can use <a href="https://github.com/andreimarcu/linx-client">linx-client</a>, which uses this API.</p>
            {{if ne .Site.Auth "none"}}<h2>Keys</h2>
            <p>This instance uses API keys, therefore you will need to provide a key for uploading and deleting files. To do so, add the <code>Linx-Api-Key</code> header with your key.</p>
            {{end}}<h2>Uploading a file</h2>
            <p>To upload a file, make a PUT request to <code>{{.Site.URL}}upload/</code> and you will get the url of your upload back.</p>
            <p><strong>Optional headers with the request</strong></p>
            {{if not .Site.ForceRandom}}<p>Randomize the filename<br><code>Linx-Randomize: yes</code></p>
            {{end}}<p>Specify a custom deletion key<br><code>Linx-Delete-Key: mysecret</code></p>
            <p>Protect file with password<br><code>Linx-Access-Key: mysecret</code></p>
            <p>Specify an expiry in seconds with <code>Linx-Expiry: 60</code>. If omitted, the instance's configured maximum applies. With no maximum, the file never expires.</p>
            <p>Get a json response<br><code>Accept: application/json</code></p>
            <p>The json response will then contain:</p>
            <blockquote><p>"url": the publicly available upload url<br>"direct_url": the url to access the file directly<br>"filename": the (optionally generated) filename<br>"delete_key": the (optionally generated) deletion key,<br>"access_key": the (optionally supplied) access key,<br>"expiry": the unix timestamp at which the file will expire (0 if never)<br>"size": the size in bytes of the file<br>"mimetype": the guessed mimetype of the file<br>"sha256sum": the sha256sum of the file,</p></blockquote>
            <p><strong>Examples</strong></p>
            <p>Uploading myphoto.jpg</p>
            <pre><code>$ curl{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -T myphoto.jpg {{.Site.URL}}upload/
{{.Site.URL}}{{if .Site.ForceRandom}}7z4h4ut.jpg{{else}}myphoto.jpg{{end}}</code></pre>
            <p>Uploading myphoto.jpg with an expiry of 20 minutes</p>
            <pre><code>$ curl{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -H "Linx-Expiry: 1200" -T myphoto.jpg {{.Site.URL}}upload/
{{.Site.URL}}{{if .Site.ForceRandom}}jm295snf.jpg{{else}}myphoto.jpg{{end}}</code></pre>
            <p>Uploading myphoto.jpg with a random filename and getting a json response:</p>
            <pre><code>$ curl{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -H "Accept: application/json"{{if not .Site.ForceRandom}} -H "Linx-Randomize: yes"{{end}} -T myphoto.jpg {{.Site.URL}}upload/
{"delete_key":"...","expiry":"0","filename":"f34h4iu.jpg","mimetype":"image/jpeg",
"sha256sum":"...","size":"...","url":"{{.Site.URL}}f34h4iu.jpg"}</code></pre>
            <h2>Overwriting a file</h2>
            <p>To overwrite a file you uploaded, simply provide the <code>Linx-Delete-Key</code> header with the original file's deletion key.</p>
            <p><strong>Example</strong></p>
            <p>To overwrite myphoto.jpg</p>
            <pre><code>$ curl{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -H "Linx-Delete-Key: mysecret" -T myphoto.jpg {{.Site.URL}}upload/
{{.Site.URL}}myphoto.jpg</code></pre>
            <h2>Deleting a file</h2>
            <p>To delete a file you uploaded, make a DELETE request to <code>{{.Site.URL}}yourfile.ext</code> with the delete key set as the <code>Linx-Delete-Key</code> header.</p>
            <p><strong>Example</strong></p>
            <p>To delete myphoto.jpg</p>
            <pre><code>$ curl{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -H "Linx-Delete-Key: mysecret" -X DELETE {{.Site.URL}}myphoto.jpg
DELETED</code></pre>
            <h2>Information about a file</h2>
            <p>To retrieve information about a file, make a GET request to the public url with the <code>Accept: application/json</code> header and you will receive a json response containing:</p>
            <blockquote><p>"url": the publicly available upload url<br>"direct_url": the url to access the file directly<br>"filename": the (optionally generated) filename<br>"expiry": the unix timestamp at which the file will expire (0 if never)<br>"size": the size in bytes of the file<br>"mimetype": the guessed mimetype of the file<br>"sha256sum": the sha256sum of the file,</p></blockquote>
            <p><strong>Example</strong></p>
            <pre><code>$ curl -H "Accept: application/json" {{.Site.URL}}myphoto.jpg
{"expiry":"0","filename":"myphoto.jpg","mimetype":"image/jpeg","sha256sum":"...","size":"..."}</code></pre>
            <h2>A paste</h2>
            <p>To paste text, make a POST form request to <code>{{.Site.URL}}upload</code> with <code>content</code>, and optionally <code>filename</code>, <code>extension</code>, <code>expires</code>, <code>randomize</code> and <code>access_key</code>. The form may be url-encoded or <code>multipart/form-data</code>. With <code>extension=auto</code> the type is read from the text: json, html, xml, log, env, yaml, ini, csv, md, a script from its shebang, else txt.</p>
            <p>The answer is a <code>303</code> whose <code>Location</code> is the paste's page, or the metadata as JSON with <code>Accept: application/json</code>. A request that sends neither an <code>Origin</code> nor a <code>Referer</code> header, as curl does, sends <code>X-Requested-With</code> instead.</p>
            <pre><code>$ curl -s -o /dev/null -w '%{redirect_url}\n'{{if ne .Site.Auth "none"}} -H "Linx-Api-Key: mysecretkey"{{end}} -H "X-Requested-With: curl" \
    --data-urlencode "content@notes.txt" -d "filename=notes" -d "extension=auto" -d "expires=3600" {{.Site.URL}}upload
{{.Site.URL}}notes.md</code></pre>
          </article>
        </div>
      </main>
      {{else if eq .Kind "custom"}}{{with .Page}}
      <main class="tool">
        <div class="wrap narrow">
          <article class="prose">{{.HTML}}</article>
        </div>
      </main>
      {{end}}
      {{end}}
      {{/* The instance's links once more at the foot: on a phone the header's links sit in a sheet
           the kit's script opens, which a visitor without JavaScript does not have. */}}
      <footer class="footer closing tool-foot">
        <div class="wrap">
          <nav class="tool-foot__links" aria-label="This instance">{{range .Site.Nav}}<a href="{{.Href}}">{{.Label}}</a>{{end}}</nav>
        </div>
      </footer>
    </noscript>
    <script type="application/json" id="linx-state">{{.StateJSON}}</script>
    <script type="module" src="{{.Site.Path}}{{.EntryModule}}"></script>
  </body>
</html>
{{define "paste-form"}}
<form method="post" action="{{.Site.Path}}upload" class="form">
  {{if not .Site.ForceRandom}}<div class="field"><label for="paste-name">Name</label><input id="paste-name" name="filename" autocomplete="off" spellcheck="false"><span class="field__hint">Leave it empty for a random name.</span></div>
  {{end}}<div class="field"><label for="paste-extension">Type</label><input id="paste-extension" name="extension" value="auto" autocomplete="off" spellcheck="false"><span class="field__hint">An extension, or auto to read it from the text.</span></div>
  <div class="field"><label for="paste-expires">Expires</label><select id="paste-expires" name="expires">{{range .Site.Expiry}}<option value="{{.Seconds}}"{{if .Default}} selected{{end}}>{{.Label}}</option>{{end}}</select></div>
  <div class="field"><label for="paste-access-key">Access password</label><input id="paste-access-key" name="access_key" type="password" autocomplete="off" minlength="8"><span class="field__hint">At least 8 characters. Limits who can open the paste; it does not encrypt it.</span></div>
  <div class="field field--full"><label for="paste-content">Text</label><textarea id="paste-content" name="content" class="paste__editor" required></textarea></div>
  <div class="btn-row"><button type="submit" class="btn btn--primary">Paste</button></div>
</form>
{{end}}`

// shellTemplate is parsed once; a syntax error here is a programming error and
// stops the process at start-up, before any request is served.
var shellTemplate = template.Must(template.New("shell").Funcs(template.FuncMap{
	"hasPrefix": func(s, prefix string) bool { return len(s) >= len(prefix) && s[:len(prefix)] == prefix },
}).Parse(shellSource))

// View is what the shell template is given. Site and StateJSON are filled by
// the server before it renders; the rest names the page and fills the noscript
// page.
type View struct {
	Title        string
	Description  string
	OGImage      string
	OGURL        string
	// Theme is the visitor's stored choice ("light" or "dark"); empty means
	// the system's, which the palette follows through prefers-color-scheme.
	Theme string
	Site         Site
	Kind         string
	Page         any
	StateJSON    template.JS
	MaxSizeHuman string
	EntryModule  string
	EntryCSS     string
}

// Render draws the shell for one page into a new document.
func Render(view *View) ([]byte, error) {
	var document bytes.Buffer
	if err := shellTemplate.Execute(&document, view); err != nil {
		return nil, err
	}
	return document.Bytes(), nil
}
