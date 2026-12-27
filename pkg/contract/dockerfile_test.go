package contract

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goodDockerfile = `# syntax=docker/dockerfile:1
# A comment.
FROM golang:1.26 AS build
USER root
WORKDIR /src
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -o /out/app .
RUN <<EOF
echo "USER 0 inside a heredoc is not an instruction"
EOF

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
EXPOSE 9090 8080/tcp
USER 65532:65532
ENTRYPOINT ["/app"]
`

func TestValidateDockerfileAccepts(t *testing.T) {
	m := Manifest{HTTP: HTTP{Port: 8080}}
	tests := map[string]string{
		"good":          goodDockerfile,
		"no syntax":     "FROM scratch\nEXPOSE 8080\nUSER 1000\n",
		"range":         "FROM scratch\nEXPOSE 8000-8100\nUSER 1000\n",
		"lower case":    "from scratch\nexpose 8080\nuser 1000\n",
		"late syntax":   "# hello\n# syntax=other/frontend\nFROM scratch\nEXPOSE 8080\nUSER 1000\n",
		"bom":           "\xef\xbb\xbf# syntax=docker/dockerfile:1\nFROM scratch\nEXPOSE 8080\nUSER 1000\n",
		"escape":        "# escape=`\nFROM scratch\nEXPOSE `\n  8080\nUSER 1000\n",
		"continuation":  "FROM scratch\nEXPOSE \\\n  # a comment\n  8080\nUSER 1000\n",
		"user in final": "FROM a AS b\nUSER 0\nFROM b\nUSER 10\nEXPOSE 8080\n",
		// Things that look like refused flags but are not RUN flags.
		"flag text in the command":               "FROM scratch\nRUN echo --network=host --device=/dev/fuse\nEXPOSE 8080\nUSER 1\n",
		"flag text in a comment":                 "FROM scratch\n# RUN --network=host true\nEXPOSE 8080\nUSER 1\n",
		"flag text in a heredoc":                 "FROM scratch\nRUN <<EOF\nRUN --network=host true\nUSER 0\nEOF\nEXPOSE 8080\nUSER 1\n",
		"flag text in a chomped doc":             "FROM scratch\nRUN <<-EOF\n\tRUN --security=insecure true\n\tEOF\nEXPOSE 8080\nUSER 1\n",
		"flag text in a string":                  "FROM scratch\nRUN echo \"--network=host\"\nEXPOSE 8080\nUSER 1\n",
		"quoted heredoc marker":                  "FROM scratch\nRUN echo \"<<X\"\nRUN --network=none true\nEXPOSE 8080\nUSER 1\n",
		"bare dashes end the flags":              "FROM scratch\nRUN -- --network=host\nEXPOSE 8080\nUSER 1\n",
		"onbuild trigger":                        "FROM scratch\nONBUILD RUN --network=host true\nEXPOSE 8080\nUSER 1\n",
		"no network":                             "FROM scratch\nRUN --network=none true\nEXPOSE 8080\nUSER 1\n",
		"sandbox security":                       "FROM scratch\nRUN --security=sandbox true\nEXPOSE 8080\nUSER 1\n",
		"bind and tmpfs mounts":                  "FROM scratch\nRUN --mount=type=bind,target=/x --mount=type=tmpfs,target=/t true\nEXPOSE 8080\nUSER 1\n",
		"cache mount":                            "FROM scratch\nRUN --mount=type=cache,target=/c true\nEXPOSE 8080\nUSER 1\n",
		"continued without flags":                "FROM scratch\nRUN echo a \\\n  --network=host\nEXPOSE 8080\nUSER 1\n",
		"expose split by a backslash":            "FROM scratch\nEXPOSE 80\\\n80\nUSER 1\n",
		"directive after a comment":              "# hello\n# syntax=evil/frontend\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
		"add local files":                        "FROM scratch\nADD ./a.tar.gz /a/\nADD --chown=1:1 a b /x/\nEXPOSE 8080\nUSER 1\n",
		"add with a url as destination only":     "FROM scratch\nADD a /http://x\nEXPOSE 8080\nUSER 1\n",
		"add a variable in the destination only": "FROM scratch\nADD a /$D\nEXPOSE 8080\nUSER 1\n",
		"add a quoted destination only":          "FROM scratch\nADD a \"/x\"\nEXPOSE 8080\nUSER 1\n",
		"add json form":                          "FROM scratch\nADD [\"a\",\"/x\"]\nEXPOSE 8080\nUSER 1\n",
		"add json form with a space":             "FROM scratch\nADD [\"a b\", \"/x\"]\nEXPOSE 8080\nUSER 1\n",
		"crlf":                                   "FROM scratch\r\nEXPOSE 8080\r\nUSER 1000\r\n",
		"from a stage by name":                   "FROM alpine AS engine-a\nFROM engine-a AS worker\nFROM worker\nEXPOSE 8080\nUSER 1\n",
		"from with a variable platform only":     "FROM --platform=$BUILDPLATFORM golang:1.26 AS build\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
		"a variable after the image":             "FROM alpine AS $NAME\nFROM scratch\nEXPOSE 8080\nUSER 1\n",
	}
	for name, df := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, ValidateDockerfile([]byte(df), m))
		})
	}
}

func TestValidateDockerfileRefuses(t *testing.T) {
	m := Manifest{HTTP: HTTP{Port: 8080}}
	tests := []struct {
		name, df, code, field string
	}{
		{"other syntax", "# syntax=docker/dockerfile:1.7-labs\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.syntax", "Dockerfile:1"},
		{"no from", "EXPOSE 8080\nUSER 1\n", "dockerfile.from", "Dockerfile"},
		{"no user", "FROM scratch\nEXPOSE 8080\n", "dockerfile.user", "Dockerfile"},
		{"user only in build stage", "FROM a\nUSER 1\nFROM scratch\nEXPOSE 8080\n", "dockerfile.user", "Dockerfile"},
		{"root user", "FROM scratch\nEXPOSE 8080\nUSER 0\n", "dockerfile.user", "Dockerfile:3"},
		{"root uid with gid", "FROM scratch\nEXPOSE 8080\nUSER 0:1000\n", "dockerfile.user", "Dockerfile:3"},
		{"named user", "FROM scratch\nEXPOSE 8080\nUSER nonroot\n", "dockerfile.user", "Dockerfile:3"},
		{"variable user", "FROM scratch\nEXPOSE 8080\nUSER $UID\n", "dockerfile.user", "Dockerfile:3"},
		{"last user is root", "FROM scratch\nUSER 1\nEXPOSE 8080\nUSER root\n", "dockerfile.user", "Dockerfile:4"},
		{"other port", "FROM scratch\nEXPOSE 9090\nUSER 1\n", "dockerfile.expose", "Dockerfile"},
		{"udp port", "FROM scratch\nEXPOSE 8080/udp\nUSER 1\n", "dockerfile.expose", "Dockerfile"},
		{"expose only in build stage", "FROM a\nEXPOSE 8080\nFROM scratch\nUSER 1\n", "dockerfile.expose", "Dockerfile"},
		{"secret mount", "FROM a\nRUN --mount=type=secret,id=x cat /run/secrets/x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"ssh mount", "FROM a\nRUN --mount=target=/x,type=ssh true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network", "FROM a\nRUN --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"insecure", "FROM a\nRUN --security=insecure true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"device", "FROM a\nRUN --device=/dev/fuse true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"device without value", "FROM a\nRUN --device true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"device split over lines", "FROM a\nRUN --device=\\\n/dev/fuse true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network split over lines", "FROM a\nRUN --network=\\\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network split in the name", "FROM a\nRUN --net\\\nwork=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network flag on its own line", "FROM a\nRUN \\\n  --network=host \\\n  true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network with a comment inside", "FROM a\nRUN --network=\\\n# note\n\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"host network behind escape `", "# escape=`\nFROM a\nRUN --network=`\nhost true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:3"},
		{"host network in upper case", "FROM a\nRUN --network=HOST true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"quoted host network", "FROM a\nRUN --network=\"host\" true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"lower-case run", "FROM a\nrun --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"variable network", "FROM a\nARG N=host\nRUN --network=$N true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:3"},
		{"variable security", "FROM a\nARG S=insecure\nRUN --security=${S} true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:3"},
		{"variable device", "FROM a\nRUN --device=$D true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"variable mount type", "FROM a\nARG T=secret\nRUN --mount=type=$T,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:3"},
		{"secret mount split over lines", "FROM a\nRUN --mount=type=\\\nsecret,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"secret mount id on the next line", "FROM a\nRUN --mount=type=secret,\\\nid=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"ssh mount split over lines", "FROM a\nRUN --mount=type=s\\\nsh true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"insecure split over lines", "FROM a\nRUN --security=\\\ninsecure true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"quoted secret mount", "FROM a\nRUN --mount=\"type=secret,id=x\" true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"secret mount in upper case", "FROM a\nRUN --mount=TYPE=Secret,id=x true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:2"},
		{"secret mount after a quoted heredoc marker", "FROM a\nRUN echo \"<<X\"\nRUN --mount=type=secret,id=x true\nX\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:3"},
		{"flag after a heredoc", "FROM a\nRUN <<EOF\nx\nEOF\nRUN --network=host true\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.run", "Dockerfile:5"},
		{"user after a heredoc", "FROM scratch\nEXPOSE 8080\nRUN <<EOF\nUSER 1\nEOF\nUSER root\n", "dockerfile.user", "Dockerfile:6"},
		{"add http", "FROM a\nADD http://example.com/x.tar /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add https upper case", "FROM a\nADD HTTPS://example.com/x.tar /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add with a flag", "FROM a\nADD --chown=1:1 https://example.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form", "FROM a\nADD [\"https://example.com/x\", \"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add git@", "FROM a\nADD git@github.com:o/r /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add ssh", "FROM a\nADD ssh://git@host/r /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add dot git", "FROM a\nADD example.com/o/r.git#main /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add split over lines", "FROM a\nADD https://\\\nexample.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add keep-git-dir", "FROM a\nADD --keep-git-dir=true ./src /src\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add source through a variable", "FROM a\nARG U=http://example.com/x\nADD $U /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:3"},
		{"add source through a braced variable", "FROM a\nARG U=http://example.com/x\nADD ${U} /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:3"},
		{"add one of several sources through a variable", "FROM a\nADD a $U /x/\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a variable inside a source", "FROM a\nADD http$S://example.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a variable on a continuation line", "FROM a\nADD a \\\n  $U \\\n  /x/\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a double quoted source", "FROM a\nADD \"a.tar\" /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a quoted remote source", "FROM a\nADD \"http://example.com/x\" /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a single quoted source", "FROM a\nADD 'a b' /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a quote inside a source", "FROM a\nADD ht\"tp\"://example.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add a backslash inside a source", "FROM a\nADD ht\\tp://example.com/x /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add an escaped space in a source", "FROM a\nADD a\\ b /x\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form with a variable", "FROM a\nADD [\"$U\", \"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form with a variable and no spaces", "FROM a\nADD [\"a\",\"$U\",\"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form with an escaped quote", "FROM a\nADD [\"a\\\"b\", \"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form with an escaped dollar", "FROM a\nADD [\"\\u0024U\", \"/x\"]\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"add json form that is not json", "FROM a\nADD ['a', '/x']\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.add", "Dockerfile:2"},
		{"too large", "FROM scratch\n" + strings.Repeat("#", maxDockerfileBytes), "dockerfile.size", "Dockerfile"},
		{"from through a variable", "ARG E=a\nFROM alpine AS a\nFROM ${E} AS worker\nFROM scratch\nEXPOSE 8080\nUSER 1\n", "dockerfile.base", "Dockerfile:3"},
		{"final from through a variable", "ARG BASE=alpine\nFROM $BASE\nEXPOSE 8080\nUSER 1\n", "dockerfile.base", "Dockerfile:2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := ValidateDockerfile([]byte(tt.df), m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
		})
	}
}

func TestValidateDockerfileFlagsAfterCommandAreIgnored(t *testing.T) {
	df := "FROM scratch\nRUN echo --network=host\nEXPOSE 8080\nUSER 1\n"
	assert.Empty(t, ValidateDockerfile([]byte(df), Manifest{HTTP: HTTP{Port: 8080}}))
}

// A Dockerfile with several refusals reports each of them, once.
func TestValidateDockerfileReportsEveryRefusal(t *testing.T) {
	df := "FROM a\nRUN --network=host --security=insecure --device=/dev/fuse --mount=type=secret,id=x true\n" +
		"FROM scratch\nEXPOSE 8080\nUSER 1\n"
	ps := ValidateDockerfile([]byte(df), Manifest{HTTP: HTTP{Port: 8080}})
	require.Len(t, ps, 4, "problems: %v", ps)
	for _, p := range ps {
		assert.Equal(t, "dockerfile.run", p.Code)
		assert.Equal(t, "Dockerfile:2", p.Field)
	}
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

// Continuation lines are joined without a separator, as BuildKit does, and the line of an instruction is the line
// it starts on.
func TestParseDockerfileJoinsContinuations(t *testing.T) {
	src := "# syntax = docker/dockerfile:1\r\n" +
		"FROM alpine\n" +
		"RUN --network=\\\n" +
		"# a comment inside the continuation\n" +
		"\n" +
		"host true\n" +
		"RUN --mount=type=cache,target=/x \\  \n" +
		"  echo hi\n"
	directives, instrs := parseDockerfile([]byte(src))
	assert.Equal(t, map[string]string{"syntax": "docker/dockerfile:1"}, directives)
	require.Len(t, instrs, 3)
	assert.Equal(t, []string{"--network=host"}, instrs[1].flags)
	assert.Equal(t, "true", instrs[1].rest)
	assert.Equal(t, 3, instrs[1].line)
	assert.Equal(t, []string{"--mount=type=cache,target=/x"}, instrs[2].flags)
	assert.Equal(t, "echo hi", strings.TrimSpace(instrs[2].rest))
	assert.Equal(t, 7, instrs[2].line)
}
