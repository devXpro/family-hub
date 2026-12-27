// Command livetest is a test viewer of the hub's live sessions, for checks by hand and test scripts (package
// livetest). It is no part of the hub: build it with go run from the repository.
//
//	livetest signup -hub https://hub.example.net -token <setup or invite token> -name "Test person" \
//	    [-account "Test family"] -person person.json -session-file session.txt
//	livetest login -person person.json -session-file session.txt
//	livetest view -hub https://hub.example.net -module browser -session l-0123456789abcdef \
//	    -session-file session.txt [-out frames/ -every 10 -png] [-for 2m] [-do "hello 390 844 3; click 0.5 0.4; ..."]
//
// signup and login write the session token into -session-file (0600) and the passkey into -person (0600); neither
// prints them. view prints one line per meta, state, text and close message, and a count of the frames; with -out it
// saves every -every-th frame there. -do runs input commands, separated by ";", once the first frame came:
//
//	hello W H SCALE · pointer PHASE X Y [BUTTON] · click X Y · wheel X Y DX DY · key PHASE KEY [CODE] [MODS]
//	press KEY [CODE] [MODS] · text WORDS… · done · wait DURATION · frame (waits for the next frame)
//
// MODS is a comma-separated list of shift, ctrl, alt and meta. view ends with the session, after -for, or on ^C, and
// exits 0 when the module or the hub closed the session with a code of the contract.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/devXpro/family-hub/internal/live/livetest"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "livetest:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: livetest signup|login|view [flags]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch args[0] {
	case "signup":
		return signup(ctx, args[1:], out)
	case "login":
		return login(ctx, args[1:], out)
	case "view":
		return view(ctx, args[1:], out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func signup(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("signup", flag.ContinueOnError)
	hub := fs.String("hub", "", "the hub's public URL")
	token := fs.String("token", "", "a setup link's or an invite's token (the part after #t=)")
	name := fs.String("name", "Test person", "the person's name")
	account := fs.String("account", "", "the family's name (a setup link only)")
	personFile := fs.String("person", "person.json", "where the passkey is written (0600)")
	sessionFile := fs.String("session-file", "session.txt", "where the session token is written (0600)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, session, err := livetest.SignUp(ctx, nil, *hub, *token, *name, *account)
	if err != nil {
		return err
	}
	if err := livetest.SavePerson(*personFile, p); err != nil {
		return err
	}
	if err := os.WriteFile(*sessionFile, []byte(session), 0o600); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "signed up %q: passkey in %s, session in %s\n", *name, *personFile, *sessionFile)
	return err
}

func login(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	personFile := fs.String("person", "person.json", "the passkey signup wrote")
	sessionFile := fs.String("session-file", "session.txt", "where the session token is written (0600)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, err := livetest.LoadPerson(*personFile)
	if err != nil {
		return err
	}
	session, err := livetest.Login(ctx, nil, p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*sessionFile, []byte(session), 0o600); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "signed in: session in %s\n", *sessionFile)
	return err
}

func view(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("view", flag.ContinueOnError)
	hub := fs.String("hub", "", "the hub's public URL")
	module := fs.String("module", "", "the module id")
	session := fs.String("session", "", "the session id, l-…")
	sessionFile := fs.String("session-file", "session.txt", "the session token signup or login wrote")
	dir := fs.String("out", "", "a directory for frames; none: frames are only counted")
	every := fs.Int("every", 1, "save every n-th frame")
	asPNG := fs.Bool("png", false, "save frames as PNG instead of the JPEG as it came")
	limit := fs.Duration("for", 0, "leave after this long; 0: when the session ends")
	script := fs.String("do", "", "input commands, separated by ;")
	if err := fs.Parse(args); err != nil {
		return err
	}
	token, err := os.ReadFile(*sessionFile)
	if err != nil {
		return err
	}
	if *limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *limit)
		defer cancel()
	}
	c, err := livetest.Dial(ctx, livetest.Config{Hub: *hub, Module: *module, Session: *session,
		Token: strings.TrimSpace(string(token))})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	frames := make(chan struct{}, 1)
	if *script != "" {
		go func() {
			if err := runScript(ctx, c, *script, frames); err != nil {
				fmt.Fprintln(os.Stderr, "livetest: input:", err)
			}
		}()
	}
	n := 0
	for {
		ev, err := c.Next(ctx)
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
			_, err = fmt.Fprintf(out, "left after %d frames\n", n)
			return err
		case err != nil:
			return err
		}
		switch ev.Kind {
		case livetest.KindFrame:
			n++
			select {
			case frames <- struct{}{}:
			default:
			}
			if *dir != "" && (n-1)%max(1, *every) == 0 {
				p, err := livetest.SaveFrame(*dir, n, ev.Frame, *asPNG)
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(out, "frame %d: %d bytes, saved %s\n", n, len(ev.Frame), p)
			} else if n%100 == 1 {
				_, _ = fmt.Fprintf(out, "frame %d: %d bytes\n", n, len(ev.Frame))
			}
		case livetest.KindClose:
			_, err := fmt.Fprintf(out, "closed %d %q after %d frames\n", ev.Code, ev.Reason, n)
			if err != nil || ev.Code >= 4000 && ev.Code < 4100 || ev.Code == 1000 {
				return err
			}
			return fmt.Errorf("the connection ended with %d", ev.Code)
		default:
			_, _ = fmt.Fprintf(out, "%s %s\n", ev.Kind, ev.Raw)
		}
	}
}

// runScript runs the input commands of -do; "frame" waits for the next frame.
func runScript(ctx context.Context, c *livetest.Client, script string, frames <-chan struct{}) error {
	for _, line := range strings.Split(script, ";") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		num := func(i int) float64 {
			if i >= len(f) {
				return 0
			}
			v, _ := strconv.ParseFloat(f[i], 64)
			return v
		}
		arg := func(i int) string {
			if i >= len(f) {
				return ""
			}
			return f[i]
		}
		mods := func(i int) []string {
			if i >= len(f) {
				return nil
			}
			return strings.Split(f[i], ",")
		}
		var err error
		switch f[0] {
		case "hello":
			err = c.Hello(ctx, int(num(1)), int(num(2)), num(3))
		case "pointer":
			err = c.Pointer(ctx, arg(1), num(2), num(3), arg(4))
		case "click":
			err = c.Click(ctx, num(1), num(2))
		case "wheel":
			err = c.Wheel(ctx, num(1), num(2), num(3), num(4))
		case "key":
			err = c.Key(ctx, arg(1), arg(2), arg(3), mods(4)...)
		case "press":
			err = c.Press(ctx, arg(1), arg(2), mods(3)...)
		case "text":
			err = c.Text(ctx, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "text")))
		case "done":
			err = c.Done(ctx)
		case "wait":
			d, perr := time.ParseDuration(arg(1))
			if perr != nil {
				return perr
			}
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return ctx.Err()
			}
		case "frame":
			select {
			case <-frames:
			case <-ctx.Done():
				return ctx.Err()
			}
		default:
			return fmt.Errorf("unknown command %q", f[0])
		}
		if err != nil {
			return err
		}
	}
	return nil
}
