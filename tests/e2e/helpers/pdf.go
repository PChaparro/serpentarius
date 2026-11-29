package helpers

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"time"

	pdfText "github.com/ledongthuc/pdf"
	pdfcpuAPI "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpuModel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"
)

// smokeHTMLTemplate is the inline fixture: a single line carrying the
// per-run {{.Marker}} so suites can assert marker propagation. The
// realistic statement fixture lives under testdata/statement.html.tmpl and
// renders through RenderStatementTemplate below.
const smokeHTMLTemplate = `<html><body><h1>Hello-{{.Marker}}</h1></body></html>`

// TemplateArgs groups the parameters for rendering an HTML template.
type TemplateArgs struct {
	Marker string // per-run uuid injected as {{.Marker}}
}

// TemplateResult carries the rendered HTML.
type TemplateResult struct {
	HTML string
}

// RenderTemplate renders the inline smoke template with the given marker.
func RenderTemplate(t *testing.T, args TemplateArgs) TemplateResult {
	t.Helper()
	require.NotEmpty(t, args.Marker, "marker must not be empty")

	tmpl, err := template.New("smoke").Parse(smokeHTMLTemplate)
	require.NoError(t, err, "parsing smoke HTML template")

	var rendered strings.Builder
	err = tmpl.Execute(&rendered, map[string]string{"Marker": args.Marker})
	require.NoError(t, err, "rendering smoke HTML template")

	html := rendered.String()
	require.Contains(t, html, args.Marker, "rendered HTML must contain the marker")

	return TemplateResult{HTML: html}
}

// statementFixturePath is the versioned bank statement fixture: a polished
// monthly statement with per-section markers derived from {{.Marker}}.
const statementFixturePath = "testdata/statement.html.tmpl"

// StatementTemplateArgs groups the parameters for rendering the statement fixture.
type StatementTemplateArgs struct {
	Marker string // per-run uuid injected as {{.Marker}}
}

// StatementTemplateResult carries the rendered statement HTML.
type StatementTemplateResult struct {
	HTML string
}

// RenderStatementTemplate renders the statement fixture with the given
// marker. Section markers derive from it as {{.Marker}}-header,
// {{.Marker}}-summary, {{.Marker}}-chart, {{.Marker}}-movements and
// {{.Marker}}-notes, so suites can assert section presence and order.
func RenderStatementTemplate(t *testing.T, args StatementTemplateArgs) StatementTemplateResult {
	t.Helper()
	require.NotEmpty(t, args.Marker, "marker must not be empty")

	raw, err := os.ReadFile(statementFixturePath)
	require.NoError(t, err, "reading statement fixture")

	tmpl, err := template.New("statement").Parse(string(raw))
	require.NoError(t, err, "parsing statement fixture")

	var rendered strings.Builder
	err = tmpl.Execute(&rendered, map[string]string{"Marker": args.Marker})
	require.NoError(t, err, "rendering statement fixture")

	html := rendered.String()
	require.Contains(t, html, args.Marker, "rendered statement must contain the marker")

	return StatementTemplateResult{HTML: html}
}

// SavePDFArgs groups the parameters for saving a PDF to disk.
type SavePDFArgs struct {
	Suite string // suite name, first segment of the file name
	Test  string // test name, second segment of the file name
	Bytes []byte // raw PDF bytes to persist
}

// SavePDFResult carries the path of the saved PDF.
type SavePDFResult struct {
	Path string
}

// SavePDF persists PDF bytes under testdata/output/<suite>-<test>-<unixnano>.pdf
// for human visual review and logs the path. The file content never decides
// the test outcome; semantic asserts do.
func SavePDF(t *testing.T, args SavePDFArgs) SavePDFResult {
	t.Helper()
	require.NotEmpty(t, args.Suite, "suite must not be empty")
	require.NotEmpty(t, args.Test, "test must not be empty")
	require.NotEmpty(t, args.Bytes, "PDF bytes must not be empty")

	outputDir := filepath.Join("testdata", "output")
	require.NoError(t, os.MkdirAll(outputDir, 0o755), "creating PDF output dir")

	fileName := args.Suite + "-" + args.Test + "-" + strconv.FormatInt(time.Now().UTC().UnixNano(), 10) + ".pdf"
	path := filepath.Join(outputDir, fileName)

	require.NoError(t, os.WriteFile(path, args.Bytes, 0o644), "writing PDF file")
	t.Logf("PDF saved at: %s", path)

	return SavePDFResult{Path: path}
}

// InspectPDFArgs groups the parameters for semantic PDF inspection.
type InspectPDFArgs struct {
	Bytes []byte // raw PDF under inspection
	// Pages is the expected page count; zero skips the page-count check.
	Pages int
	// Markers must each appear in the extracted text; nil skips the text check.
	Markers []string
	// MarkerOrder must appear in the extracted text in the given order, using
	// each marker's first occurrence.
	MarkerOrder []string
	// NoBookmarks asserts the PDF carries no outline entries.
	NoBookmarks bool
}

// InspectPDFResult carries the text extracted from the PDF for extra asserts.
type InspectPDFResult struct {
	Text string
}

// InspectPDF asserts the observable PDF contract: magic bytes, parseability
// and page count via pdfcpu, plus marker presence in the extracted text via
// a pure-Go text extractor. It never compares golden bytes: Chromium embeds
// fresh timestamps and document IDs on every render.
func InspectPDF(t *testing.T, args InspectPDFArgs) InspectPDFResult {
	t.Helper()
	require.NotEmpty(t, args.Bytes, "PDF bytes must not be empty")
	require.True(t, bytes.HasPrefix(args.Bytes, []byte("%PDF-")),
		"PDF must start with the magic bytes %PDF-")

	pageCount, err := pdfcpuAPI.PageCount(
		bytes.NewReader(args.Bytes),
		pdfcpuModel.NewDefaultConfiguration(),
	)
	require.NoError(t, err, "PDF must be parseable by pdfcpu")

	if args.Pages > 0 {
		require.Equal(t, args.Pages, pageCount,
			"PDF page count must match the number of rendered items")
	}

	var text string
	if len(args.Markers) > 0 || len(args.MarkerOrder) > 0 {
		reader, err := pdfText.NewReader(bytes.NewReader(args.Bytes), int64(len(args.Bytes)))
		require.NoError(t, err, "text extractor must open the PDF")

		// Fonts are resolved per page on purpose: merged documents can reuse
		// a font name for distinct font objects, so a cache shared across
		// pages decodes later pages with the first page encoding.
		var texts strings.Builder
		for i := 1; i <= reader.NumPage(); i++ {
			page := reader.Page(i)

			fonts := make(map[string]*pdfText.Font, len(page.Fonts()))
			for _, name := range page.Fonts() {
				font := page.Font(name)
				fonts[name] = &font
			}

			pageText, err := page.GetPlainText(fonts)
			require.NoError(t, err, "text extraction must succeed")
			texts.WriteString(pageText)
		}
		text = texts.String()

		for _, marker := range args.Markers {
			require.NotEmpty(t, marker, "markers must not be empty")
			require.Contains(t, text, marker,
				"extracted text must contain the marker")
		}

		lastIndex := -1
		for _, marker := range args.MarkerOrder {
			index := strings.Index(text, marker)
			require.Greater(t, index, lastIndex,
				"marker %q must appear in page order", marker)
			lastIndex = index
		}
	}

	if args.NoBookmarks {
		bookmarks, err := pdfcpuAPI.Bookmarks(bytes.NewReader(args.Bytes), pdfcpuModel.NewDefaultConfiguration())
		require.NoError(t, err, "bookmark inspection must succeed")
		require.Empty(t, bookmarks, "merged PDF must not carry outline entries")
	}

	return InspectPDFResult{Text: text}
}
