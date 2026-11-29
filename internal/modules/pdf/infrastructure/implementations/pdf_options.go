package implementations

import (
	"fmt"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
	"github.com/go-rod/rod/lib/proto"
)

// buildPDFOptions maps an item configuration to Chromium print options.
func buildPDFOptions(config *dto.ItemConfig) *proto.PagePrintToPDF {
	pdfOpts := &proto.PagePrintToPDF{}
	if config == nil {
		return pdfOpts
	}

	if config.Orientation != nil {
		pdfOpts.Landscape = *config.Orientation == "landscape"
	}

	if config.DisplayHeaderFooter != nil {
		pdfOpts.DisplayHeaderFooter = *config.DisplayHeaderFooter
	}

	if config.PrintBackground != nil {
		pdfOpts.PrintBackground = *config.PrintBackground
	}

	if config.Scale != nil {
		pdfOpts.Scale = config.Scale
	}

	if config.Size != nil {
		if config.Size.Width != nil {
			pdfOpts.PaperWidth = config.Size.Width
		}
		if config.Size.Height != nil {
			pdfOpts.PaperHeight = config.Size.Height
		}
	}

	if config.Margin != nil {
		if config.Margin.TopInches != nil {
			pdfOpts.MarginTop = config.Margin.TopInches
		}
		if config.Margin.BottomInches != nil {
			pdfOpts.MarginBottom = config.Margin.BottomInches
		}
		if config.Margin.LeftInches != nil {
			pdfOpts.MarginLeft = config.Margin.LeftInches
		}
		if config.Margin.RightInches != nil {
			pdfOpts.MarginRight = config.Margin.RightInches
		}
	}

	if config.PageRange != nil {
		pdfOpts.PageRanges = fmt.Sprintf("%d-%d", config.PageRange.Start, config.PageRange.End)
	}

	if config.HeaderHTML != nil {
		pdfOpts.HeaderTemplate = *config.HeaderHTML
	}

	if config.FooterHTML != nil {
		pdfOpts.FooterTemplate = *config.FooterHTML
	}

	return pdfOpts
}
