package browser

import (
	"context"
	"errors"
	"sync"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// NewRod returns a Browser backed by go-rod driving a headless
// (or headed) Chromium. Actual launch happens in Launch; the
// constructor is cheap and always succeeds so tests can wire
// through configuration up front.
func NewRod(opts Options) Browser {
	return &rodBrowser{opts: opts}
}

type rodBrowser struct {
	opts    Options
	mu      sync.Mutex
	l       *launcher.Launcher
	browser *rod.Browser
	page    *rod.Page
}

func (b *rodBrowser) Launch(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.browser != nil {
		return errors.New("browser: already launched")
	}

	l := launcher.New().Headless(b.opts.Headless)
	if b.opts.BinaryPath != "" {
		l = l.Bin(b.opts.BinaryPath)
	}

	for _, a := range b.opts.ExtraArgs {
		l = l.Append("", a)
	}

	url, err := l.Launch()
	if err != nil {
		return err
	}

	br := rod.New().ControlURL(url)
	if err := br.Connect(); err != nil {
		l.Cleanup()
		return err
	}

	b.l = l
	b.browser = br
	return nil
}

func (b *rodBrowser) Navigate(ctx context.Context, url string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.browser == nil {
		return errors.New("browser: not launched")
	}

	page, err := b.browser.Page(proto.TargetCreateTarget{URL: url})
	if err != nil {
		return err
	}

	b.page = page
	return page.WaitLoad()
}

func (b *rodBrowser) Close(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.browser == nil {
		return nil
	}

	err := b.browser.Close()
	if b.l != nil {
		b.l.Cleanup()
	}

	b.browser = nil
	b.page = nil
	b.l = nil
	return err
}
