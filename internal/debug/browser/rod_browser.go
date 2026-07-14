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

	pausedFn  PausedHandler
	resumedFn ResumedHandler
	bindingFn BindingCalledHandler
	unsub     func()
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

func (b *rodBrowser) OnPaused(fn PausedHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.pausedFn = fn
}

func (b *rodBrowser) OnResumed(fn ResumedHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.resumedFn = fn
}

func (b *rodBrowser) Resume(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerResume{}).Call(page)
}

func (b *rodBrowser) Pause(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerPause{}).Call(page)
}

func (b *rodBrowser) StepOver(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerStepOver{}).Call(page)
}

func (b *rodBrowser) StepInto(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerStepInto{}).Call(page)
}

func (b *rodBrowser) StepOut(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerStepOut{}).Call(page)
}

func (b *rodBrowser) EnableDebugger(ctx context.Context) error {
	b.mu.Lock()
	page := b.page
	if page == nil {
		page = b.pageFallback()
	}

	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: cannot enable debugger before Navigate")
	}

	_, err := (&proto.DebuggerEnable{}).Call(page)
	if err != nil {
		return err
	}

	b.subscribeEvents(page)
	return nil
}

func (b *rodBrowser) subscribeEvents(page *rod.Page) {
	b.mu.Lock()
	if b.unsub != nil {
		b.unsub()
		b.unsub = nil
	}

	b.mu.Unlock()

	pausedCh := make(chan *proto.DebuggerPaused)
	resumedCh := make(chan *proto.DebuggerResumed)
	bindingCh := make(chan *proto.RuntimeBindingCalled, 32)

	pausedWait := page.EachEvent(func(e *proto.DebuggerPaused) {
		select {
		case pausedCh <- e:
		default:
		}
	})

	resumedWait := page.EachEvent(func(e *proto.DebuggerResumed) {
		select {
		case resumedCh <- e:
		default:
		}
	})

	bindingWait := page.EachEvent(func(e *proto.RuntimeBindingCalled) {
		select {
		case bindingCh <- e:
		default:
		}
	})

	go pausedWait()
	go resumedWait()
	go bindingWait()

	go func() {
		for ev := range pausedCh {
			b.mu.Lock()
			fn := b.pausedFn
			b.mu.Unlock()

			if fn == nil {
				continue
			}

			frames := make([]CDPFrame, 0, len(ev.CallFrames))
			for _, f := range ev.CallFrames {
				url := ""
				if f.URL != "" {
					url = f.URL
				}

				col := 0
				if f.Location != nil {
					col = 0
					if f.Location.ColumnNumber != nil {
						col = *f.Location.ColumnNumber
					}
				}

				line := 0
				if f.Location != nil {
					line = f.Location.LineNumber
				}

				name := f.FunctionName

				scopes := make([]CDPScope, 0, len(f.ScopeChain))
				for _, s := range f.ScopeChain {
					sc := CDPScope{Type: string(s.Type), Name: s.Name}
					if s.Object != nil {
						sc.ObjectID = string(s.Object.ObjectID)
					}

					scopes = append(scopes, sc)
				}

				var this *CDPRemoteObject
				if f.This != nil {
					this = convertRemoteObject(f.This)
				}

				frames = append(frames, CDPFrame{
					CallFrameID:  string(f.CallFrameID),
					FunctionName: name,
					URL:          url,
					LineNumber:   line,
					ColumnNumber: col,
					ScopeChain:   scopes,
					This:         this,
				})
			}

			hit := make([]string, 0, len(ev.HitBreakpoints))
			for _, id := range ev.HitBreakpoints {
				hit = append(hit, id)
			}

			fn(context.Background(), PausedEvent{
				Reason:           string(ev.Reason),
				HitBreakpointIDs: hit,
				CallFrames:       frames,
			})
		}
	}()

	go func() {
		for range resumedCh {
			b.mu.Lock()
			fn := b.resumedFn
			b.mu.Unlock()

			if fn != nil {
				fn(context.Background())
			}
		}
	}()

	go func() {
		for ev := range bindingCh {
			b.mu.Lock()
			fn := b.bindingFn
			b.mu.Unlock()

			if fn != nil {
				fn(context.Background(), ev.Name, ev.Payload)
			}
		}
	}()

	b.mu.Lock()
	b.unsub = func() {
		close(bindingCh)
		close(pausedCh)
		close(resumedCh)
	}

	b.mu.Unlock()
}

func (b *rodBrowser) SetBreakpointByURL(ctx context.Context, spec BreakpointSpec) (BreakpointHandle, error) {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return BreakpointHandle{}, errors.New("browser: not navigated")
	}

	col := spec.ColumnNumber
	res, err := (&proto.DebuggerSetBreakpointByURL{
		URLRegex:     spec.URLRegex,
		LineNumber:   spec.LineNumber,
		ColumnNumber: &col,
		Condition:    spec.Condition,
	}).Call(page)
	if err != nil {
		return BreakpointHandle{}, err
	}

	locs := make([]BreakpointLocation, 0, len(res.Locations))
	for _, l := range res.Locations {
		bl := BreakpointLocation{LineNumber: l.LineNumber}
		if l.ColumnNumber != nil {
			bl.ColumnNumber = *l.ColumnNumber
		}

		locs = append(locs, bl)
	}

	return BreakpointHandle{ID: string(res.BreakpointID), Locations: locs}, nil
}

func (b *rodBrowser) GetProperties(ctx context.Context, objectID string) ([]CDPProperty, error) {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return nil, errors.New("browser: not navigated")
	}

	res, err := (&proto.RuntimeGetProperties{
		ObjectID:      proto.RuntimeRemoteObjectID(objectID),
		OwnProperties: true,
	}).Call(page)
	if err != nil {
		return nil, err
	}

	out := make([]CDPProperty, 0, len(res.Result))
	for _, p := range res.Result {
		prop := CDPProperty{Name: p.Name, Writable: p.Writable, Enumerable: p.Enumerable}
		if p.Value != nil {
			prop.Value = convertRemoteObject(p.Value)
		}

		out = append(out, prop)
	}

	return out, nil
}

func convertRemoteObject(ro *proto.RuntimeRemoteObject) *CDPRemoteObject {
	if ro == nil {
		return nil
	}

	out := &CDPRemoteObject{
		Type:        string(ro.Type),
		Subtype:     string(ro.Subtype),
		ClassName:   ro.ClassName,
		ObjectID:    string(ro.ObjectID),
		Description: ro.Description,
	}

	if !ro.Value.Nil() {
		if raw, err := ro.Value.MarshalJSON(); err == nil {
			out.Value = raw
		}
	}

	return out
}

func (b *rodBrowser) EvaluateGlobal(ctx context.Context, expression string) (*CDPRemoteObject, error) {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return nil, errors.New("browser: not navigated")
	}

	res, err := (&proto.RuntimeEvaluate{
		Expression:    expression,
		ReturnByValue: false,
	}).Call(page)
	if err != nil {
		return nil, err
	}

	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Text
		if res.ExceptionDetails.Exception != nil && res.ExceptionDetails.Exception.Description != "" {
			msg = res.ExceptionDetails.Exception.Description
		}

		return nil, errors.New(msg)
	}

	return convertRemoteObject(res.Result), nil
}

func (b *rodBrowser) AddBinding(ctx context.Context, name string) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.RuntimeAddBinding{Name: name}).Call(page)
}

func (b *rodBrowser) OnBindingCalled(fn BindingCalledHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.bindingFn = fn
}

func (b *rodBrowser) EvaluateOnCallFrame(ctx context.Context, callFrameID, expression string) (*CDPRemoteObject, error) {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return nil, errors.New("browser: not navigated")
	}

	res, err := (&proto.DebuggerEvaluateOnCallFrame{
		CallFrameID:  proto.DebuggerCallFrameID(callFrameID),
		Expression:   expression,
		ReturnByValue: false,
	}).Call(page)
	if err != nil {
		return nil, err
	}

	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Text
		if res.ExceptionDetails.Exception != nil && res.ExceptionDetails.Exception.Description != "" {
			msg = res.ExceptionDetails.Exception.Description
		}

		return nil, errors.New(msg)
	}

	return convertRemoteObject(res.Result), nil
}

func (b *rodBrowser) RemoveBreakpoint(ctx context.Context, id string) error {
	b.mu.Lock()
	page := b.page
	b.mu.Unlock()

	if page == nil {
		return errors.New("browser: not navigated")
	}

	return (&proto.DebuggerRemoveBreakpoint{BreakpointID: proto.DebuggerBreakpointID(id)}).Call(page)
}

func (b *rodBrowser) pageFallback() *rod.Page {
	if b.browser == nil {
		return nil
	}

	pages, err := b.browser.Pages()
	if err != nil || len(pages) == 0 {
		return nil
	}

	return pages[0]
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
