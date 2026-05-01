package browser

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/chromedp/chromedp"
)

// Controller manages a Chrome browser instance via CDP.
type Controller struct {
	allocCtx    context.Context
	allocCancel context.CancelFunc

	mu          sync.Mutex
	initialized bool
}

// Global controller instance (lazy init).
var (
	globalCtrl *Controller
	ctrlOnce   sync.Once
)

// GetController returns the global browser controller.
func GetController() *Controller {
	ctrlOnce.Do(func() {
		globalCtrl = &Controller{}
	})
	return globalCtrl
}

// TabInfo describes a browser tab.
type TabInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Init initializes the Chrome browser instance.
func (c *Controller) Init(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.initialized {
		return nil
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", false),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("start-maximized", true),
	)

	c.allocCtx, c.allocCancel = chromedp.NewExecAllocator(ctx, opts...)

	// Verify browser starts by creating and closing a context
	bctx, cancel := chromedp.NewContext(c.allocCtx)
	defer cancel()

	if err := chromedp.Run(bctx); err != nil {
		c.allocCancel()
		return fmt.Errorf("browser init: %w", err)
	}

	c.initialized = true
	slog.Info("browser controller initialized")
	return nil
}

// GetTabs returns the list of open browser tabs.
func (c *Controller) GetTabs(ctx context.Context) ([]TabInfo, error) {
	if err := c.ensureInit(ctx); err != nil {
		return nil, err
	}

	infos, err := chromedp.Targets(c.allocCtx)
	if err != nil {
		return nil, fmt.Errorf("get targets: %w", err)
	}

	var tabs []TabInfo
	for _, info := range infos {
		if info.Type == "page" {
			tabs = append(tabs, TabInfo{
				ID:    info.TargetID.String(),
				Title: info.Title,
				URL:   info.URL,
			})
		}
	}
	return tabs, nil
}

// SwitchTab switches to a tab by its target ID.
func (c *Controller) SwitchTab(ctx context.Context, tabID string) error {
	if err := c.ensureInit(ctx); err != nil {
		return err
	}
	slog.Info("switch tab", "tab_id", tabID)
	return nil
}

// GetHTML retrieves the current page outer HTML.
func (c *Controller) GetHTML(ctx context.Context) (string, error) {
	if err := c.ensureInit(ctx); err != nil {
		return "", err
	}

	bctx, cancel := c.newBrowserContext(ctx)
	defer cancel()

	var html string
	err := chromedp.Run(bctx,
		chromedp.WaitReady("body", chromedp.ByQuery),
		chromedp.OuterHTML("html", &html, chromedp.ByQuery),
	)
	if err != nil {
		return "", fmt.Errorf("get HTML: %w", err)
	}
	return html, nil
}

// ExecuteJS runs JavaScript in the browser and returns the result.
func (c *Controller) ExecuteJS(ctx context.Context, script string) (any, error) {
	if err := c.ensureInit(ctx); err != nil {
		return nil, err
	}

	bctx, cancel := c.newBrowserContext(ctx)
	defer cancel()

	var result any
	err := chromedp.Run(bctx,
		chromedp.Evaluate(script, &result),
	)
	if err != nil {
		return nil, fmt.Errorf("execute JS: %w", err)
	}
	return result, nil
}

// Navigate opens a URL in the browser.
func (c *Controller) Navigate(ctx context.Context, url string) error {
	if err := c.ensureInit(ctx); err != nil {
		return err
	}

	bctx, cancel := c.newBrowserContext(ctx)
	defer cancel()

	return chromedp.Run(bctx,
		chromedp.Navigate(url),
		chromedp.WaitReady("body", chromedp.ByQuery),
	)
}

// Close shuts down the browser.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.allocCancel != nil {
		c.allocCancel()
		c.initialized = false
	}
}

func (c *Controller) ensureInit(ctx context.Context) error {
	c.mu.Lock()
	initialized := c.initialized
	c.mu.Unlock()
	if initialized {
		return nil
	}
	return c.Init(ctx)
}

func (c *Controller) newBrowserContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return chromedp.NewContext(c.allocCtx)
}
