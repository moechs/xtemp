package web

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedAssets(t *testing.T) {
	fsys := FS()
	for _, name := range []string{"index.html", "styles.css", "app.js", "github.svg"} {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
	index, _ := fs.ReadFile(fsys, "index.html")
	html := string(index)
	if !strings.Contains(html, `src="/static/app.js"`) || !strings.Contains(html, `href="/static/styles.css"`) {
		t.Fatal("index.html must reference external embedded assets")
	}
	if strings.Contains(html, "style=") || strings.Contains(html, "<style") || strings.Contains(html, "<script>") {
		t.Fatal("index.html must not contain inline styles or scripts (CSP)")
	}
	if ContentType("app.js") != "application/javascript; charset=utf-8" || ContentType("styles.css") != "text/css; charset=utf-8" || ContentType("github.svg") != "image/svg+xml" {
		t.Fatal("unexpected static content types")
	}
}

func TestCopyFallbackUsesVisibleOffscreenHelper(t *testing.T) {
	css, _ := fs.ReadFile(FS(), "styles.css")
	js, _ := fs.ReadFile(FS(), "app.js")
	if !strings.Contains(string(css), ".copy-helper") {
		t.Fatal("styles.css missing .copy-helper class")
	}
	if !strings.Contains(string(js), "copy-helper") || strings.Contains(string(js), "textarea.classList.add('hidden-input')") {
		t.Fatal("app.js must use the offscreen copy-helper class for clipboard fallback")
	}
}

func TestWebUsesUploadEndpoint(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	html, _ := fs.ReadFile(FS(), "index.html")
	if !strings.Contains(string(js), "const UPLOAD_ENDPOINT = '/upload';") {
		t.Fatal("app.js must upload to /upload")
	}
	if !strings.Contains(string(js), "/upload/") || !strings.Contains(string(html), "/upload/") {
		t.Fatal("curl examples must reference /upload/")
	}
}

func TestWebLocalizationAndDynamicCurlExamples(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	htmlBytes, _ := fs.ReadFile(FS(), "index.html")
	html := string(htmlBytes)
	if strings.Contains(html, "your-server.com") || strings.Contains(string(js), "your-server.com") {
		t.Fatal("web page must not hardcode a server domain")
	}
	if !strings.Contains(string(js), "navigator.language") || !strings.Contains(string(js), "window.location.origin") {
		t.Fatal("curl examples must be derived from the browser origin with browser language detection")
	}
	for _, key := range []string{"curlOnceDesc", "curlKeepDesc"} {
		if !strings.Contains(html, `data-i18n="`+key+`"`) {
			t.Fatalf("index.html missing command description %q", key)
		}
	}
	if strings.Count(html, `<pre id="curlCommand1"`) != 1 || strings.Count(html, `<pre id="curlCommand2"`) != 1 {
		t.Fatal("once and keep curl examples must use separate code blocks")
	}
	if !strings.Contains(html, `lang="en"`) || !strings.Contains(string(js), "zh: {") {
		t.Fatal("web page must support English and Chinese localization")
	}
	if !strings.Contains(html, `data-lang="en"`) || !strings.Contains(html, `data-lang="zh"`) {
		t.Fatal("web page must provide a manual language switch")
	}
	if strings.Contains(html, `id="acceptanceInput"`) {
		t.Fatal("terms acceptance must not require typing ACCEPT")
	}
	if strings.Contains(html, `>2026<`) || !strings.Contains(string(js), "new Date().getFullYear()") {
		t.Fatal("footer year must be derived at runtime")
	}
	if !strings.Contains(html, `src="/static/github.svg"`) || strings.Contains(html, ">GitHub</a>") {
		t.Fatal("footer must use the embedded GitHub icon instead of text")
	}
	if !strings.Contains(html, `id="qrPanel"`) || !strings.Contains(string(js), "data.qr_url") {
		t.Fatal("result view must include the built-in QR code panel")
	}
}

func TestWebStartsWithVisibleContentAndRecoversConfig(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	html, _ := fs.ReadFile(FS(), "index.html")
	if !strings.Contains(string(html), `class="card section-visible" id="acceptanceSection"`) {
		t.Fatal("acceptance section must be visible before JavaScript runs")
	}
	if !strings.Contains(string(js), "visibilitychange") || !strings.Contains(string(js), "AbortController") {
		t.Fatal("app.js must retry configuration with a timeout when the tab becomes visible")
	}
	if !strings.Contains(string(js), "beforeunload") {
		t.Fatal("app.js must warn before unloading with an unsent file or active upload")
	}
}

func TestUploadProgressControlsAndKeyboardGuard(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	html, _ := fs.ReadFile(FS(), "index.html")
	if !strings.Contains(string(js), "event.target !== el.uploadArea") {
		t.Fatal("upload area keyboard handling must ignore child controls")
	}
	if !strings.Contains(string(html), `id="cancelUploadButton"`) || !strings.Contains(string(js), "xhr.timeout") {
		t.Fatal("upload progress must expose timeout and cancel controls")
	}
	for _, key := range []string{"cancelUpload", "uploadTimeout"} {
		if !strings.Contains(string(js), key+":") {
			t.Fatalf("missing i18n key %q", key)
		}
	}
	if !strings.Contains(string(js), "upload_max_duration_seconds") || !strings.Contains(string(js), "state.xhr !== xhr") {
		t.Fatal("upload timeout must follow server configuration and abort must ignore reset-triggered aborts")
	}
}
