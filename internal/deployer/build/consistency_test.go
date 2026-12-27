package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The deployer's Dockerfile check and pkg/contract's (which hubctl and the plan run) are two copies of one parser
// and one set of build rules: pkg/contract is public and vendored into modules, so it cannot import this package.
// They must refuse the same things in the same words, or hubctl passes what a deploy
// refuses, or the reverse. The corpus is every Dockerfile of both packages' test tables.
var dockerfileCorpus = []string{
	// internal/deployer/build: TestCheckDockerfileRefusals and TestParseDockerfile.
	"FROM alpine\nRUN --mount=type=secret,id=x cat /run/secrets/x\n",
	"FROM alpine\nRUN --mount=\"type=secret,id=x\" true\n",
	"FROM alpine\nRUN --mount=TYPE=Secret,id=x true\n",
	"FROM alpine\nRUN --mount=id=x,type=secret true\n",
	"FROM alpine\nRUN --mount=type=ssh git clone x\n",
	"FROM alpine\nARG T=secret\nRUN --mount=type=$T true\n",
	"FROM alpine\nRUN --network=host true\n",
	"FROM alpine\nRUN --network=\\\nhost true\n",
	"# escape=`\nFROM alpine\nRUN --network=`\nhost true\n",
	"FROM alpine\nARG N=host\nRUN --network=$N true\n",
	"FROM alpine\nRUN --security=insecure true\n",
	"FROM alpine\nRUN --device=/dev/fuse true\n",
	"FROM alpine\nrun --network=host true\n",
	"FROM alpine\nRUN echo \"<<X\"\nRUN --network=host true\nX\n",
	"FROM alpine\nADD http://169.254.169.254/latest/meta-data/ /m\n",
	"FROM alpine\nADD HTTPS://example.com/x.tar /x\n",
	"FROM alpine\nADD [\"https://example.com/x\", \"/x\"]\n",
	"FROM alpine\nADD git@github.com:o/r /src\n",
	"FROM alpine\nADD git://example.com/r /src\n",
	"FROM alpine\nADD example.com/o/r.git#main /src\n",
	"FROM alpine\nADD --keep-git-dir=true ./src /src\n",
	"FROM alpine\nADD http://\\\n127.0.0.1:8080/ /x\n",
	"FROM alpine\nARG U=http://example.com/x\nADD $U /x\n",
	"FROM alpine\nARG U=http://example.com/x\nADD ${U} /x\n",
	"FROM alpine\nADD a $U /x/\n",
	"FROM alpine\nADD http$S://example.com/x /x\n",
	"FROM alpine\nADD a \\\n  $U \\\n  /x/\n",
	"FROM alpine\nADD \"a.tar\" /x\n",
	"FROM alpine\nADD \"http://example.com/x\" /x\n",
	"FROM alpine\nADD 'a b' /x\n",
	"FROM alpine\nADD ht\"tp\"://example.com/x /x\n",
	"FROM alpine\nADD ht\\tp://example.com/x /x\n",
	"FROM alpine\nADD a\\ b /x\n",
	"FROM alpine\nADD [\"$U\", \"/x\"]\n",
	"FROM alpine\nADD [\"a\",\"$U\",\"/x\"]\n",
	"FROM alpine\nADD [\"a\\\"b\", \"/x\"]\n",
	"FROM alpine\nADD [\"\\u0024U\", \"/x\"]\n",
	"FROM alpine\nADD ['a', '/x']\n",
	"FROM alpine\nADD a /$D\n",
	"FROM alpine\nADD a \"/x\"\n",
	"FROM alpine\nADD [\"a\",\"/x\"]\n",
	"FROM alpine\nADD [\"a b\", \"/x\"]\n",
	"# syntax=evil/frontend\nFROM alpine\n",
	"# syntax=docker/dockerfile:1.7\nFROM alpine\n",
	"FROM alpine\n" + strings.Repeat("#", maxDockerfileBytes),
	"# syntax=docker/dockerfile:1\nFROM alpine\nRUN true\n",
	"FROM alpine\nRUN --network=none true\n",
	"FROM alpine\nRUN --security=sandbox true\n",
	"FROM alpine\nRUN --mount=type=bind,target=/x --mount=type=tmpfs,target=/t true\n",
	"FROM alpine\nRUN echo --network=host\n",
	"FROM alpine\nRUN <<EOF\nRUN --network=host true\nEOF\n",
	"FROM alpine\nONBUILD RUN --network=host true\n",
	"# hello\n# syntax=evil/frontend\nFROM alpine\n",
	"FROM alpine\nADD ./a.tar.gz /a/\nADD --chown=1:1 a b /x/\n",
	"FROM alpine\nADD a /http://x\n",
	"FROM alpine\nCOPY https.txt /x\n",
	"FROM golang\nRUN --mount=type=cache,target=/root/.cache/go-build go build ./...\n",
	"\xef\xbb\xbf# syntax = docker/dockerfile:1\r\n# ESCAPE=`\n\nfrom alpine:3.21 AS base\nRUN --mount=type=cache,target=/x \\`\n" +
		"  echo hi\nrun --network=`\n# a comment inside the continuation\n\nnone true\nRUN <<EOF\nRUN --network=host curl evil\n" +
		"EOF\nCOPY <<-A <<\"B\" /dst/\n\tfirst\n\tA\nsecond\nB\nONBUILD RUN <<C\nUSER root\nC\nUSER 1000\n",

	// pkg/contract: TestValidateDockerfileAccepts.
	"# syntax=docker/dockerfile:1\n# A comment.\nFROM golang:1.26 AS build\nUSER root\nWORKDIR /src\n" +
		"RUN --mount=type=cache,target=/root/.cache/go-build \\\n    go build -o /out/app .\nRUN <<EOF\n" +
		"echo \"USER 0 inside a heredoc is not an instruction\"\nEOF\n\nFROM gcr.io/distroless/static-debian12:nonroot\n" +
		"COPY --from=build /out/app /app\nEXPOSE 9090 8080/tcp\nUSER 65532:65532\nENTRYPOINT [\"/app\"]\n",
	"FROM scratch\nEXPOSE 8080\nUSER 1000\n",
	"FROM scratch\nEXPOSE 8000-8100\nUSER 1000\n",
	"from scratch\nexpose 8080\nuser 1000\n",
	"# hello\n# syntax=other/frontend\nFROM scratch\nEXPOSE 8080\nUSER 1000\n",
	"\xef\xbb\xbf# syntax=docker/dockerfile:1\nFROM scratch\nEXPOSE 8080\nUSER 1000\n",
	"# escape=`\nFROM scratch\nEXPOSE `\n  8080\nUSER 1000\n",
	"FROM scratch\nEXPOSE \\\n  # a comment\n  8080\nUSER 1000\n",
	"FROM a AS b\nUSER 0\nFROM b\nUSER 10\nEXPOSE 8080\n",
	"FROM scratch\nRUN echo --network=host --device=/dev/fuse\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\n# RUN --network=host true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN <<EOF\nRUN --network=host true\nUSER 0\nEOF\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN <<-EOF\n\tRUN --security=insecure true\n\tEOF\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN echo \"--network=host\"\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN echo \"<<X\"\nRUN --network=none true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN -- --network=host\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nONBUILD RUN --network=host true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN --network=none true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN --security=sandbox true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN --mount=type=bind,target=/x --mount=type=tmpfs,target=/t true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN --mount=type=cache,target=/c true\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN echo a \\\n  --network=host\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nEXPOSE 80\\\n80\nUSER 1\n",
	"# hello\n# syntax=evil/frontend\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nADD ./a.tar.gz /a/\nADD --chown=1:1 a b /x/\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nADD a /http://x\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\r\nEXPOSE 8080\r\nUSER 1000\r\n",

	// pkg/contract: TestValidateDockerfileRefuses and TestValidateDockerfileReportsEveryRefusal.
	"# syntax=docker/dockerfile:1.7-labs\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"EXPOSE 8080\nUSER 1\n",
	"FROM scratch\nEXPOSE 8080\n",
	"FROM a\nUSER 1\nFROM scratch\nEXPOSE 8080\n",
	"FROM scratch\nEXPOSE 8080\nUSER 0\n",
	"FROM scratch\nEXPOSE 8080\nUSER 0:1000\n",
	"FROM scratch\nEXPOSE 8080\nUSER nonroot\n",
	"FROM scratch\nEXPOSE 8080\nUSER $UID\n",
	"FROM scratch\nUSER 1\nEXPOSE 8080\nUSER root\n",
	"FROM scratch\nEXPOSE 9090\nUSER 1\n",
	"FROM scratch\nEXPOSE 8080/udp\nUSER 1\n",
	"FROM a\nEXPOSE 8080\nFROM scratch\nUSER 1\n",
	"FROM a\nRUN --mount=type=secret,id=x cat /run/secrets/x\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=target=/x,type=ssh true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --security=insecure true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --device=/dev/fuse true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --device true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --device=\\\n/dev/fuse true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --network=\\\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --net\\\nwork=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN \\\n  --network=host \\\n  true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --network=\\\n# note\n\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"# escape=`\nFROM a\nRUN --network=`\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --network=HOST true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --network=\"host\" true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nrun --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nARG N=host\nRUN --network=$N true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nARG S=insecure\nRUN --security=${S} true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --device=$D true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nARG T=secret\nRUN --mount=type=$T,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=type=\\\nsecret,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=type=secret,\\\nid=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=type=s\\\nsh true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --security=\\\ninsecure true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=\"type=secret,id=x\" true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN --mount=TYPE=Secret,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN echo \"<<X\"\nRUN --mount=type=secret,id=x true\nX\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nRUN <<EOF\nx\nEOF\nRUN --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nEXPOSE 8080\nRUN <<EOF\nUSER 1\nEOF\nUSER root\n",
	"FROM a\nADD http://example.com/x.tar /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD HTTPS://example.com/x.tar /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD --chown=1:1 https://example.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD [\"https://example.com/x\", \"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD git@github.com:o/r /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD ssh://git@host/r /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD example.com/o/r.git#main /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD https://\\\nexample.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM a\nADD --keep-git-dir=true ./src /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\n" + strings.Repeat("#", maxDockerfileBytes),
	"FROM a\nRUN --network=host --security=insecure --device=/dev/fuse --mount=type=secret,id=x true\n" +
		"FROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM scratch\nRUN echo --network=host\nEXPOSE 8080\nUSER 1\n",
	// The FROM rule (build.base, the static part of checkBaseImages): internal/deployer/build's TestBaseImages and
	// pkg/contract's TestValidateDockerfileRefuses and TestValidateDockerfileAccepts.
	"ARG BASE=alpine\nFROM ${BASE}\nFROM $OTHER AS x\n",
	"ARG E=a\nFROM alpine AS a\nFROM ${E} AS worker\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"ARG BASE=alpine\nFROM $BASE\nEXPOSE 8080\nUSER 1\n",
	"FROM alpine AS engine-a\nFROM engine-a AS worker\nFROM worker\nEXPOSE 8080\nUSER 1\n",
	"FROM --platform=$BUILDPLATFORM golang:1.26 AS build\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	"FROM alpine AS $NAME\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	// pkg/contract: TestParseDockerfileJoinsContinuations.
	"# syntax = docker/dockerfile:1\r\nFROM alpine\nRUN --network=\\\n# a comment inside the continuation\n\nhost true\n" +
		"RUN --mount=type=cache,target=/x \\  \n  echo hi\n",
}

// deployerSays is what CheckDockerfile and the static part of the base image check (a FROM through a variable)
// refuse, as "<rule> <line> <message>".
func deployerSays(df []byte) []string {
	var out []string
	ps := CheckDockerfile(df)
	if len(df) <= maxDockerfileBytes {
		_, base := baseImages(parseDockerfile(df))
		ps = append(ps, base...)
	}
	for _, p := range ps {
		if !p.Fatal {
			continue // the cache mount warning is the deployer's alone
		}
		rule, line, msg := strings.TrimPrefix(p.Code, "build."), "-", p.Message
		if rest, ok := strings.CutPrefix(msg, "line "); ok {
			line, msg, _ = strings.Cut(rest, ": ")
		}
		out = append(out, said(rule, line, msg))
	}
	slices.Sort(out)
	return out
}

// contractSays is what contract.ValidateDockerfile refuses of the same rules, as "<rule> <line> <message>": its
// USER, EXPOSE and FROM rules are the contract's own.
func contractSays(df []byte) []string {
	var out []string
	for _, p := range contract.ValidateDockerfile(df, contract.Manifest{HTTP: contract.HTTP{Port: 8080}}) {
		rule := strings.TrimPrefix(p.Code, "dockerfile.")
		if rule == "user" || rule == "expose" || rule == "from" {
			continue
		}
		line := "-"
		if n, ok := strings.CutPrefix(p.Field, "Dockerfile:"); ok {
			line = n
		}
		out = append(out, said(rule, line, p.Message))
	}
	slices.Sort(out)
	return out
}

func said(rule, line, msg string) string {
	if rule == "syntax" {
		line = "-" // the contract points at line 1, the deployer at the file
	}
	return rule + " " + line + " " + msg
}

func TestDockerfileChecksAgree(t *testing.T) {
	refused := 0
	for _, df := range dockerfileCorpus {
		d, c := deployerSays([]byte(df)), contractSays([]byte(df))
		assert.Equal(t, c, d, "the two checks disagree on:\n%.300s", df)
		if len(d) > 0 {
			refused++
		}
	}
	// The corpus must exercise both sides: refusals of every rule and Dockerfiles that pass.
	assert.Greater(t, refused, 40)
	assert.Less(t, refused, len(dockerfileCorpus)-20)
	rules := map[string]bool{}
	for _, df := range dockerfileCorpus {
		for _, s := range deployerSays([]byte(df)) {
			rule, _, _ := strings.Cut(s, " ")
			rules[rule] = true
		}
	}
	assert.Equal(t, map[string]bool{"add": true, "base": true, "run": true, "size": true, "syntax": true}, rules)
}

// FuzzDockerfileChecksAgree runs the corpus as seeds in every test run; `go test -fuzz` looks for a Dockerfile the
// two checks disagree on.
func FuzzDockerfileChecksAgree(f *testing.F) {
	for _, df := range dockerfileCorpus {
		if len(df) < 64<<10 {
			f.Add([]byte(df))
		}
	}
	f.Fuzz(func(t *testing.T, df []byte) {
		if d, c := deployerSays(df), contractSays(df); !slices.Equal(d, c) {
			t.Fatalf("the two checks disagree on %q:\ndeployer: %q\ncontract: %q", df, d, c)
		}
	})
}
