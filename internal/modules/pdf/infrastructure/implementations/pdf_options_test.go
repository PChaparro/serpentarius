package implementations

import (
	"testing"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
	"github.com/PChaparro/serpentarius/internal/testutils"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

// pdfOptionsCase is one row of the buildPDFOptions matrix. Expected values are
// literals, never derived from production logic.
type pdfOptionsCase struct {
	name   string
	config *dto.ItemConfig
	want   *proto.PagePrintToPDF
}

func TestBuildPDFOptions(t *testing.T) {
	cases := []pdfOptionsCase{
		{
			name:   "nil config returns empty options",
			config: nil,
			want:   &proto.PagePrintToPDF{},
		},
		{
			name:   "landscape orientation enables landscape",
			config: &dto.ItemConfig{Orientation: testutils.StrPtr("landscape")},
			want:   &proto.PagePrintToPDF{Landscape: true},
		},
		{
			name:   "partial size width only",
			config: &dto.ItemConfig{Size: &dto.PageSize{Width: testutils.FloatPtr(8.27)}},
			want:   &proto.PagePrintToPDF{PaperWidth: testutils.FloatPtr(8.27)},
		},
		{
			name: "partial margin top only",
			config: &dto.ItemConfig{Margin: &dto.PageMargin{
				TopInches: testutils.FloatPtr(0.5),
			}},
			want: &proto.PagePrintToPDF{MarginTop: testutils.FloatPtr(0.5)},
		},
		{
			name:   "pageRange formats start-end",
			config: &dto.ItemConfig{PageRange: &dto.PageRange{Start: 1, End: 3}},
			want:   &proto.PagePrintToPDF{PageRanges: "1-3"},
		},
		{
			name: "full config combines everything",
			config: &dto.ItemConfig{
				Orientation:         testutils.StrPtr("landscape"),
				DisplayHeaderFooter: testutils.BoolPtr(true),
				PrintBackground:     testutils.BoolPtr(true),
				Scale:               testutils.FloatPtr(0.8),
				Size:                &dto.PageSize{Width: testutils.FloatPtr(11.7), Height: testutils.FloatPtr(16.5)},
				Margin: &dto.PageMargin{
					TopInches:    testutils.FloatPtr(1),
					BottomInches: testutils.FloatPtr(1),
					LeftInches:   testutils.FloatPtr(1),
					RightInches:  testutils.FloatPtr(1),
				},
				PageRange:  &dto.PageRange{Start: 2, End: 4},
				HeaderHTML: testutils.StrPtr("<h>h</h>"),
				FooterHTML: testutils.StrPtr("<f>f</f>"),
			},
			want: &proto.PagePrintToPDF{
				Landscape:           true,
				DisplayHeaderFooter: true,
				PrintBackground:     true,
				Scale:               testutils.FloatPtr(0.8),
				PaperWidth:          testutils.FloatPtr(11.7),
				PaperHeight:         testutils.FloatPtr(16.5),
				MarginTop:           testutils.FloatPtr(1),
				MarginBottom:        testutils.FloatPtr(1),
				MarginLeft:          testutils.FloatPtr(1),
				MarginRight:         testutils.FloatPtr(1),
				PageRanges:          "2-4",
				HeaderTemplate:      "<h>h</h>",
				FooterTemplate:      "<f>f</f>",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, buildPDFOptions(tc.config))
		})
	}
}
