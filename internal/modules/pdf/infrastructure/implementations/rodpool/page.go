package rodpool

import (
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// pageInstance tracks a page together with the incognito context that owns it.
type pageInstance struct {
	page           *rod.Page
	incognito      *rod.Browser
	browser        *browserInstance
	renders        int
	createdAt      time.Time
	leased         bool
	idleTimer      *time.Timer
	idleGeneration uint64
}

// newPage uses one incognito context per page so cookies and storage never leak
// between renders; the context is closed with the page.
func newPage(browser *browserInstance) (*pageInstance, error) {
	incognito, err := browser.browser.Incognito()
	if err != nil {
		return nil, fmt.Errorf("create incognito context: %w", err)
	}

	page, err := incognito.Page(proto.TargetCreateTarget{})
	if err != nil {
		_ = incognito.Close()
		return nil, fmt.Errorf("create page: %w", err)
	}

	return &pageInstance{
		page:      page,
		incognito: incognito,
		browser:   browser,
		createdAt: time.Now(),
	}, nil
}

func (p *pageInstance) close() {
	_ = p.page.Close()
	_ = p.incognito.Close()
}

func (p *pageInstance) recyclable(config Config) bool {
	return p.renders >= config.PageMaxRenders || time.Since(p.createdAt) >= config.PageMaxAge
}
