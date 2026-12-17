package web

import (
	"io/fs"
	"regexp"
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

func TestWebUploadFeedbackAndAccessibility(t *testing.T) {
	jsBytes, _ := fs.ReadFile(FS(), "app.js")
	htmlBytes, _ := fs.ReadFile(FS(), "index.html")
	cssBytes, _ := fs.ReadFile(FS(), "styles.css")
	js := string(jsBytes)
	html := string(htmlBytes)
	css := string(cssBytes)

	if !strings.Contains(html, `role="progressbar"`) || !strings.Contains(html, `aria-valuenow="0"`) ||
		!strings.Contains(html, `aria-valuemax="100"`) {
		t.Fatal("progress ring must expose progressbar semantics")
	}
	if !strings.Contains(js, "setAttribute('aria-valuenow'") || !strings.Contains(js, "aria-valuetext") {
		t.Fatal("progress updates must keep aria-valuenow and aria-valuetext in sync")
	}
	if !strings.Contains(js, "xhr.upload.addEventListener('load'") || !strings.Contains(js, "processingUpload") {
		t.Fatal("upload progress must switch to a server-processing state once the body is sent")
	}
	if !strings.Contains(js, "Retry-After") || !strings.Contains(js, "retryUpload") {
		t.Fatal("concurrent upload rejection must offer a manual retry using Retry-After")
	}
	if strings.Contains(js, "setTimeout(() => uploadFile") {
		t.Fatal("upload retries must be user-triggered, never automatic")
	}
	if !strings.Contains(js, "el.deleteDialog.showModal()") {
		t.Fatal("delete confirmation must use the in-page dialog")
	}
	if !strings.Contains(html, `id="deleteDialog"`) || !strings.Contains(html, `aria-labelledby="deleteDialogTitle"`) {
		t.Fatal("delete confirmation dialog must exist with an accessible name")
	}
	if !strings.Contains(js, "showModal") || !strings.Contains(js, "focus({ preventScroll: true })") {
		t.Fatal("dialog must be modal and section switches must hand focus over")
	}
	if !strings.Contains(css, ".confirm-dialog") || !strings.Contains(css, ".progress-circle.processing") {
		t.Fatal("dialog and processing state need styles")
	}
}

func TestUploadButtonPromptsForFileSelection(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	html, _ := fs.ReadFile(FS(), "index.html")
	if !strings.Contains(string(html), `data-i18n="chooseFile"`) {
		t.Fatal("upload button must advertise file selection before a file is chosen")
	}
	for _, key := range []string{"chooseFile", "startUpload"} {
		if !strings.Contains(string(js), key+":") {
			t.Fatalf("missing i18n key %q", key)
		}
	}
	if !strings.Contains(string(js), "function syncUploadButton()") || !strings.Contains(string(js), "el.fileInput.click()") {
		t.Fatal("upload button label must follow the selection state and open the picker when nothing is chosen")
	}
}

func TestLocalizedMessagesCoverBothLocales(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	src := string(js)
	start := strings.Index(src, "const MESSAGES = {")
	end := strings.Index(src, "const FILE_SIZE_UNITS")
	if start < 0 || end < start {
		t.Fatal("app.js must define the MESSAGES table before FILE_SIZE_UNITS")
	}
	block := src[start:end]
	enStart := strings.Index(block, "en: {")
	zhStart := strings.Index(block, "zh: {")
	if enStart < 0 || zhStart < enStart {
		t.Fatal("MESSAGES must declare the en and zh tables")
	}
	keyPattern := regexp.MustCompile(`(?m)^\s{6}(\w+):`)
	collect := func(part string) map[string]bool {
		keys := make(map[string]bool)
		for _, m := range keyPattern.FindAllStringSubmatch(part, -1) {
			keys[m[1]] = true
		}
		return keys
	}
	en := collect(block[enStart:zhStart])
	zh := collect(block[zhStart:])
	for key := range en {
		if !zh[key] {
			t.Fatalf("message %q is missing from the zh table", key)
		}
	}
	for key := range zh {
		if !en[key] {
			t.Fatalf("message %q is missing from the en table", key)
		}
	}
}

func TestUserFacingStatusTextIsLocalized(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	src := string(js)
	if strings.Contains(src, "data.message ||") || strings.Contains(src, "data.error ||") {
		t.Fatal("user-facing messages must come from the i18n table, not the English API payload")
	}
	for _, key := range []string{"httpStatusError", "networkError", "fileNotFound"} {
		if strings.Count(src, key+":") != 2 {
			t.Fatalf("message %q must be defined for both locales", key)
		}
	}
	if !strings.Contains(src, "toLocaleString(") {
		t.Fatal("timestamps from the API must be rendered in the reader's locale")
	}
}

func TestResultViewShowsFileSize(t *testing.T) {
	js, _ := fs.ReadFile(FS(), "app.js")
	html, _ := fs.ReadFile(FS(), "index.html")
	if !strings.Contains(string(html), `id="resultSize"`) {
		t.Fatal("result view must render the uploaded file size")
	}
	if !strings.Contains(string(js), "data.size") || !strings.Contains(string(js), "state.resultSize") {
		t.Fatal("app.js must read the upload response size and keep it for locale switches")
	}
}
