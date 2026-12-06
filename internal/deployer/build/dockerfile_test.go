package build

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDockerfile(t *testing.T) {
	src := "\xef\xbb\xbf# syntax = docker/dockerfile:1\r\n" +
		"# ESCAPE=`\n" +
		"\n" +
		"from alpine:3.21 AS base\n" +
		"RUN --mount=type=cache,target=/x \\`\n" +
		"  echo hi\n" +
		"run --network=`\n" +
		"# a comment inside the continuation\n" +
		"\n" +
		"none true\n" +
		"RUN <<EOF\n" +
		"RUN --network=host curl evil\n" +
		"EOF\n" +
		"COPY <<-A <<\"B\" /dst/\n" +
		"\tfirst\n" +
		"\tA\n" +
		"second\n" +
		"B\n" +
		"ONBUILD RUN <<C\n" +
		"USER root\n" +
		"C\n" +
		"USER 1000\n"
	df := parseDockerfile([]byte(src))
	assert.Equal(t, map[string]string{"syntax": "docker/dockerfile:1", "escape": "`"}, df.directives)

	var got []string
	for _, in := range df.instrs {
		got = append(got, in.cmd+" "+strings.Join(in.flags, ",")+"|"+in.rest)
	}
	assert.Equal(t, []string{
		"FROM |alpine:3.21 AS base",
		"RUN --mount=type=cache,target=/x|\\  echo hi", // with escape=` the backslash is plain text
		"RUN --network=none|true",                      // joined without a separator, as BuildKit does
		"RUN |<<EOF",
		"COPY |<<-A <<\"B\" /dst/",
		"ONBUILD |RUN <<C",
		"USER |1000",
	}, got)
	assert.Equal(t, 4, df.instrs[0].line)
}

func TestExtractFlags(t *testing.T) {
	tests := []struct {
		in    string
		rest  string
		flags []string
	}{
		{" --network=host true", "true", []string{"--network=host"}},
		{` --mount="type=secret,id=x" cat /run/secrets/x`, "cat /run/secrets/x", []string{"--mount=type=secret,id=x"}},
		{` --mount=type=se\cret true`, "true", []string{"--mount=type=secret"}},
		{" -- --network=host", " --network=host", nil}, // a bare -- ends the flags
		{" echo --network=host", "echo --network=host", nil},
		{" --a --b", "", []string{"--a", "--b"}},
		{"", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			rest, flags := extractFlags(tt.in)
			assert.Equal(t, tt.rest, rest)
			assert.Equal(t, tt.flags, flags)
		})
	}
}

// Every build feature the deployer never grants is refused statically, whatever way it is spelled.
func TestCheckDockerfileRefusals(t *testing.T) {
	tests := []struct {
		name string
		src  string
		code string // "" when no problem is expected
	}{
		{"secret mount", "FROM alpine\nRUN --mount=type=secret,id=x cat /run/secrets/x\n", "build.run"},
		{"quoted secret mount", "FROM alpine\nRUN --mount=\"type=secret,id=x\" true\n", "build.run"},
		{"secret mount in upper case", "FROM alpine\nRUN --mount=TYPE=Secret,id=x true\n", "build.run"},
		{"secret mount, type last", "FROM alpine\nRUN --mount=id=x,type=secret true\n", "build.run"},
		{"ssh mount", "FROM alpine\nRUN --mount=type=ssh git clone x\n", "build.run"},
		{"variable mount type", "FROM alpine\nARG T=secret\nRUN --mount=type=$T true\n", "build.run"},
		{"host network", "FROM alpine\nRUN --network=host true\n", "build.run"},
		{"host network split over lines", "FROM alpine\nRUN --network=\\\nhost true\n", "build.run"},
		{"host network behind escape `", "# escape=`\nFROM alpine\nRUN --network=`\nhost true\n", "build.run"},
		{"variable network", "FROM alpine\nARG N=host\nRUN --network=$N true\n", "build.run"},
		{"insecure", "FROM alpine\nRUN --security=insecure true\n", "build.run"},
		{"device", "FROM alpine\nRUN --device=/dev/fuse true\n", "build.run"},
		{"lower-case run", "FROM alpine\nrun --network=host true\n", "build.run"},
		{"after a quoted heredoc marker", "FROM alpine\nRUN echo \"<<X\"\nRUN --network=host true\nX\n", "build.run"},
		{"add http", "FROM alpine\nADD http://169.254.169.254/latest/meta-data/ /m\n", "build.add"},
		{"add https in upper case", "FROM alpine\nADD HTTPS://example.com/x.tar /x\n", "build.add"},
		{"add json form", "FROM alpine\nADD [\"https://example.com/x\", \"/x\"]\n", "build.add"},
		{"add git@", "FROM alpine\nADD git@github.com:o/r /src\n", "build.add"},
		{"add git://", "FROM alpine\nADD git://example.com/r /src\n", "build.add"},
		{"add a .git url with a ref", "FROM alpine\nADD example.com/o/r.git#main /src\n", "build.add"},
		{"add keep-git-dir", "FROM alpine\nADD --keep-git-dir=true ./src /src\n", "build.add"},
		{"add split over lines", "FROM alpine\nADD http://\\\n127.0.0.1:8080/ /x\n", "build.add"},
		{"add source through a variable", "FROM alpine\nARG U=http://example.com/x\nADD $U /x\n", "build.add"},
		{"add source through a braced variable", "FROM alpine\nARG U=http://example.com/x\nADD ${U} /x\n", "build.add"},
		{"add one of several sources through a variable", "FROM alpine\nADD a $U /x/\n", "build.add"},
		{"add a variable inside a source", "FROM alpine\nADD http$S://example.com/x /x\n", "build.add"},
		{"add a variable on a continuation line", "FROM alpine\nADD a \\\n  $U \\\n  /x/\n", "build.add"},
		{"add a double quoted source", "FROM alpine\nADD \"a.tar\" /x\n", "build.add"},
		{"add a quoted remote source", "FROM alpine\nADD \"http://example.com/x\" /x\n", "build.add"},
		{"add a single quoted source", "FROM alpine\nADD 'a b' /x\n", "build.add"},
		{"add a quote inside a source", "FROM alpine\nADD ht\"tp\"://example.com/x /x\n", "build.add"},
		{"add a backslash inside a source", "FROM alpine\nADD ht\\tp://example.com/x /x\n", "build.add"},
		{"add an escaped space in a source", "FROM alpine\nADD a\\ b /x\n", "build.add"},
		{"add json form with a variable", "FROM alpine\nADD [\"$U\", \"/x\"]\n", "build.add"},
		{"add json form with a variable and no spaces", "FROM alpine\nADD [\"a\",\"$U\",\"/x\"]\n", "build.add"},
		{"add json form with an escaped quote", "FROM alpine\nADD [\"a\\\"b\", \"/x\"]\n", "build.add"},
		{"add json form with an escaped dollar", "FROM alpine\nADD [\"\\u0024U\", \"/x\"]\n", "build.add"},
		{"add json form that is not json", "FROM alpine\nADD ['a', '/x']\n", "build.add"},
		{"another frontend", "# syntax=evil/frontend\nFROM alpine\n", "build.syntax"},
		{"a newer frontend tag", "# syntax=docker/dockerfile:1.7\nFROM alpine\n", "build.syntax"},
		{"too large", "FROM alpine\n" + strings.Repeat("#", maxDockerfileBytes), "build.size"},
		{"allowed frontend", "# syntax=docker/dockerfile:1\nFROM alpine\nRUN true\n", ""},
		{"no network", "FROM alpine\nRUN --network=none true\n", ""},
		{"sandbox security", "FROM alpine\nRUN --security=sandbox true\n", ""},
		{"bind and tmpfs mounts", "FROM alpine\nRUN --mount=type=bind,target=/x --mount=type=tmpfs,target=/t true\n", ""},
		{"flag text in the command", "FROM alpine\nRUN echo --network=host\n", ""},
		{"flag text in a heredoc", "FROM alpine\nRUN <<EOF\nRUN --network=host true\nEOF\n", ""},
		{"onbuild trigger", "FROM alpine\nONBUILD RUN --network=host true\n", ""},
		{"a directive after a comment is a comment", "# hello\n# syntax=evil/frontend\nFROM alpine\n", ""},
		{"add local files", "FROM alpine\nADD ./a.tar.gz /a/\nADD --chown=1:1 a b /x/\n", ""},
		{"add with a url as destination only", "FROM alpine\nADD a /http://x\n", ""},
		{"add a variable in the destination only", "FROM alpine\nADD a /$D\n", ""},
		{"add a quoted destination only", "FROM alpine\nADD a \"/x\"\n", ""},
		{"add json form", "FROM alpine\nADD [\"a\",\"/x\"]\n", ""},
		{"add json form with a space", "FROM alpine\nADD [\"a b\", \"/x\"]\n", ""},
		{"copy is not add", "FROM alpine\nCOPY https.txt /x\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := CheckDockerfile([]byte(tt.src))
			if tt.code == "" {
				assert.Empty(t, ps)
				return
			}
			require.Len(t, ps, 1, "%v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.True(t, ps[0].Fatal)
		})
	}
}

func TestCheckDockerfileCacheMountWarns(t *testing.T) {
	ps := CheckDockerfile([]byte("FROM golang\nRUN --mount=type=cache,target=/root/.cache/go-build go build ./...\n"))
	require.Len(t, ps, 1)
	assert.Equal(t, "build.cache", ps[0].Code)
	assert.False(t, ps[0].Fatal)
	assert.Contains(t, ps[0].Message, "starts empty, and the module is built without the layer cache")
}

func TestBaseImages(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		images []string
		lines  []string // the problems' messages start with these
	}{
		{"one image", "FROM alpine:3.21\nUSER 1\n", []string{"alpine:3.21"}, nil},
		{"stages are not images", "FROM golang:1.26 AS Build\nRUN true\nFROM build\nFROM BUILD AS again\nFROM scratch\n",
			[]string{"golang:1.26"}, nil},
		{"a platform flag", "FROM --platform=$BUILDPLATFORM golang:1.26 AS build\nFROM gcr.io/distroless/static:nonroot\n",
			[]string{"golang:1.26", "gcr.io/distroless/static:nonroot"}, nil},
		{"each image once", "FROM alpine AS a\nFROM alpine AS b\n", []string{"alpine"}, nil},
		{"a name before its stage is an image", "FROM alpine AS alpine\nFROM alpine\n", []string{"alpine"}, nil},
		{"a variable", "ARG BASE=alpine\nFROM ${BASE}\nFROM $OTHER AS x\n", nil, []string{"line 2:", "line 3:"}},
		{"lower case", "from alpine\nfrom scratch\n", []string{"alpine"}, nil},
		{"after a continuation", "FROM \\\n  alpine:3.21\n", []string{"alpine:3.21"}, nil},
		{"none", "# just a comment\n", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			images, ps := baseImages(parseDockerfile([]byte(tt.src)))
			assert.Equal(t, tt.images, images)
			require.Len(t, ps, len(tt.lines), "%v", ps)
			for i, p := range ps {
				assert.Equal(t, "build.base", p.Code)
				assert.True(t, p.Fatal)
				assert.True(t, strings.HasPrefix(p.Message, tt.lines[i]), p.Message)
			}
		})
	}
}
