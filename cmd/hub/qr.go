package main

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"

	"rsc.io/qr"
)

// qrFlag, as the first word after `hub admin`, prints a QR code of the first https link in the command's output after
// that output, for a phone's camera: `hub admin --qr setup-link`. The command itself never sees the flag.
const qrFlag = "--qr"

// quietZone is the white border around the code, in modules; scanners need some, and the terminal's own background
// may be dark.
const quietZone = 2

// linkPattern finds a link in an admin command's output; the links the hub prints have no spaces.
var linkPattern = regexp.MustCompile(`https://[^\s"'<>]+`)

// firstLink returns the first https link in out, or "".
func firstLink(out []byte) string {
	return string(linkPattern.Find(out))
}

// writeQR draws text as a QR code with Unicode half blocks, two modules per character cell, black on white whatever
// the terminal's colours (ANSI: black foreground, white background).
func writeQR(w io.Writer, text string) error {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return fmt.Errorf("qr: %w", err)
	}
	const (
		on  = "\x1b[30;47m"
		off = "\x1b[0m"
	)
	var b strings.Builder
	lo, hi := -quietZone, code.Size+quietZone
	for y := lo; y < hi; y += 2 {
		b.WriteString(on)
		for x := lo; x < hi; x++ {
			// Black reports false outside the code, which draws the quiet zone.
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString(off + "\n")
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// runAdminQR runs an admin command through run, which writes its output to stdout as it comes, and then prints a QR
// code of the first https link in it. A command that fails, or prints no link, prints no code.
func runAdminQR(stdout io.Writer, run func(stdout io.Writer) int) int {
	var seen bytes.Buffer
	code := run(io.MultiWriter(stdout, &seen))
	if code != 0 {
		return code
	}
	link := firstLink(seen.Bytes())
	if link == "" {
		return code
	}
	_, _ = fmt.Fprintln(stdout, "\nThe same link as a QR code, for your phone's camera:")
	_, _ = fmt.Fprintln(stdout)
	if err := writeQR(stdout, link); err != nil {
		_, _ = fmt.Fprintln(stdout, "(no QR code:", err.Error()+")")
	}
	return code
}
