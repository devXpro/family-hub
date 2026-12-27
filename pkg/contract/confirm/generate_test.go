package confirm

// docs/snippets/generate-vector.json holds the vectors of the generator (Generate) for the iPhone app's tests and any
// other client: rules, the random byte stream each one reads, the value made, its length and how many bytes it used,
// and rules no value fits. The streams are made deterministically: SHA-256 of "generate-vector/<name>/<counter>"
// (counter 0, 1, …), concatenated, after a fixed prefix for the cases that need a particular start; so the file is the
// same every time it is made. TestGenerateVector checks that the file is exactly what this package makes, and replays
// every case. To write it again:
// go test ./pkg/contract/confirm -run TestGenerateVector -update

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const generateVectorPath = "../../../docs/snippets/generate-vector.json"

type generateCase struct {
	Name     string                `json:"name"`
	Rule     contract.GenerateRule `json:"rule"`
	RNG      string                `json:"rng,omitempty"` // hex
	Length   int                   `json:"length,omitempty"`
	Password string                `json:"password,omitempty"`
	Used     int                   `json:"used,omitempty"`
	Error    string                `json:"error,omitempty"` // "rules"
}

type generateVector struct {
	Comment   string            `json:"comment"`
	Version   int               `json:"version"`
	Alphabets map[string]string `json:"alphabets"`
	Cases     []generateCase    `json:"cases"`
}

// generateStream is the stream of case name: prefix, then SHA-256 of "generate-vector/<name>/<counter>" for counter
// 0, 1, … concatenated, blocks bytes of it in all.
func generateStream(name string, prefix []byte, blocks int) []byte {
	out := append([]byte(nil), prefix...)
	for i := range blocks {
		sum := sha256.Sum256([]byte("generate-vector/" + name + "/" + strconv.Itoa(i)))
		out = append(out, sum[:]...)
	}
	return out
}

// generateOn runs Generate over stream and reports the bytes it used.
func generateOn(stream []byte, r contract.GenerateRule) (string, int, error) {
	src := bytes.NewReader(stream)
	value, err := Generate(src, r, nil)
	return value, len(stream) - src.Len(), err
}

// lettersOnly is a prefix whose first candidate of rule basic/20 has lower and upper case letters but no digit: the
// 18 characters of a 20-character basic value, alternately 'a'..'i' and 'A'..'I' (bytes below 52 pick letters), so
// the candidate is "aAbBcC-dDeEfF-gGhHiI".
func lettersOnly() []byte {
	p := make([]byte, 0, 18)
	for i := range 18 {
		if i%2 == 0 {
			p = append(p, byte(i/2)) // 'a' + i/2
		} else {
			p = append(p, byte(26+i/2)) // 'A' + i/2
		}
	}
	return p
}

// makeGenerateVector makes the content of docs/snippets/generate-vector.json.
func makeGenerateVector(t *testing.T) []byte {
	t.Helper()
	basic20 := contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic}
	cases := []struct {
		name   string
		rule   contract.GenerateRule
		prefix []byte
	}{
		{"default", basic20, nil},
		{"length 8 becomes the floor of 12", contract.GenerateRule{Length: 8, Symbols: contract.SymbolsBasic}, nil},
		{"max 10 caps the length", contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic, Max: 10}, nil},
		{"max 8 lowers the floor to 8", contract.GenerateRule{Length: 8, Symbols: contract.SymbolsNone, Max: 8}, nil},
		{"max 10 and length 8 becomes 10", contract.GenerateRule{Length: 8, Symbols: contract.SymbolsBasic, Max: 10}, nil},
		{"none with max 16", contract.GenerateRule{Length: 20, Symbols: contract.SymbolsNone, Max: 16}, nil},
		{"extended with min 30", contract.GenerateRule{Length: 20, Symbols: contract.SymbolsExtended, Min: 30}, nil},
		{"extended, 12 characters", contract.GenerateRule{Length: 12, Symbols: contract.SymbolsExtended}, nil},
		{"max_consecutive 1", contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic, MaxConsecutive: 1}, nil},
		{"the first candidate lacks a digit", basic20, lettersOnly()},
		{"bytes from 248 are skipped", basic20, []byte{0xff, 0xf8, 0x00, 0xfa, 0xfb, 0x3d, 0xfc, 0xfd, 0xfe, 0x34}},
		// The whole first candidate from the prefix: 0xe1 (225) and 0xff skipped, then "__aA0bB1c2dC".
		{"extended skips bytes from 225", contract.GenerateRule{Length: 12, Symbols: contract.SymbolsExtended},
			[]byte{0xe1, 0xff, 0x4a, 0xe0, 0x00, 0x1a, 0x34, 0x01, 0x1b, 0x35, 0x02, 0x36, 0x03, 0x1c}},
		{"64 characters basic", contract.GenerateRule{Length: 64, Symbols: contract.SymbolsBasic}, nil},
		{"64 characters extended", contract.GenerateRule{Length: 64, Symbols: contract.SymbolsExtended}, nil},
	}
	v := generateVector{
		Comment: "Test vectors of the generator of a mint (docs/CONTRACT.md \"Minting a bundle\"): rng is the random " +
			"byte stream in hex, read one byte at a time; used is how many bytes the generator consumed (reading past " +
			"the stream is a failure); length is the value's length. pkg/contract/confirm's TestGenerateVector makes " +
			"this file and checks it.",
		Version: 1,
		Alphabets: map[string]string{"lower": AlphabetLower, "upper": AlphabetUpper, "digit": AlphabetDigit,
			"symbol": AlphabetSymbol},
	}
	for _, c := range cases {
		stream := generateStream(c.name, c.prefix, 64)
		value, used, err := generateOn(stream, c.rule)
		require.NoError(t, err, c.name)
		// Keep the prefix and the whole SHA-256 blocks the value used, so that the stream goes on past it.
		keep := len(c.prefix) + (max(used-len(c.prefix), 0)/sha256.Size+1)*sha256.Size
		v.Cases = append(v.Cases, generateCase{Name: c.name, Rule: c.rule, RNG: hex.EncodeToString(stream[:keep]),
			Length: len(value), Password: value, Used: used})
	}
	v.Cases = append(v.Cases,
		generateCase{Name: "impossible", Rule: contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic,
			Min: 40, Max: 30}, Error: "rules"},
		generateCase{Name: "min above a max below the floor", Rule: contract.GenerateRule{Length: 8,
			Symbols: contract.SymbolsNone, Min: 12, Max: 10}, Error: "rules"},
	)
	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

func TestGenerateVector(t *testing.T) {
	made := makeGenerateVector(t)
	if *update {
		require.NoError(t, os.WriteFile(generateVectorPath, made, 0o644)) //nolint:gosec // G306: a published test vector
	}
	raw, err := os.ReadFile(generateVectorPath)
	require.NoError(t, err)
	require.Equal(t, string(made), string(raw), "run go test ./pkg/contract/confirm -run TestGenerateVector -update")

	var v generateVector
	require.NoError(t, json.Unmarshal(raw, &v))
	require.Equal(t, 1, v.Version)
	assert.Len(t, v.Alphabets["lower"]+v.Alphabets["upper"]+v.Alphabets["digit"], 62)
	assert.Len(t, v.Alphabets["symbol"], 13)
	names := map[string]bool{}
	for _, c := range v.Cases {
		names[c.Name] = true
		if c.Error != "" {
			require.Equal(t, "rules", c.Error, c.Name)
			_, err := GenerateLength(c.Rule)
			require.ErrorIs(t, err, ErrRules, c.Name)
			_, err = Generate(rand.Reader, c.Rule, nil)
			require.ErrorIs(t, err, ErrRules, c.Name)
			continue
		}
		require.NoError(t, checkGenerateRule("rule", c.Rule), c.Name)
		stream, err := hex.DecodeString(c.RNG)
		require.NoError(t, err, c.Name)
		value, used, err := generateOn(stream, c.Rule)
		require.NoError(t, err, c.Name)
		assert.Equal(t, c.Password, value, c.Name)
		assert.Equal(t, c.Used, used, c.Name)
		assert.Len(t, value, c.Length, c.Name)
		n, err := GenerateLength(c.Rule)
		require.NoError(t, err, c.Name)
		assert.Equal(t, n, c.Length, c.Name)
		assert.Less(t, c.Used, len(stream), "%s: the stream goes on past the value", c.Name)
		_, _, err = generateOn(stream[:c.Used-1], c.Rule)
		require.ErrorIs(t, err, io.EOF, "%s: one byte less runs past the stream", c.Name)
	}
	for _, want := range []string{"default", "impossible", "the first candidate lacks a digit", "bytes from 248 are skipped",
		"64 characters basic", "max_consecutive 1"} {
		assert.True(t, names[want], want)
	}
}

// TestGenerateVectorShapes checks what the special cases of the vector are there for.
func TestGenerateVectorShapes(t *testing.T) {
	raw, err := os.ReadFile(generateVectorPath)
	require.NoError(t, err)
	var v generateVector
	require.NoError(t, json.Unmarshal(raw, &v))
	cases := map[string]generateCase{}
	for _, c := range v.Cases {
		cases[c.Name] = c
	}
	def := cases["default"]
	assert.Equal(t, byte('-'), def.Password[6])
	assert.Equal(t, byte('-'), def.Password[13])
	assert.Equal(t, 2, strings.Count(def.Password, "-"))
	assert.Equal(t, 12, cases["length 8 becomes the floor of 12"].Length)
	assert.Equal(t, 10, cases["max 10 caps the length"].Length)
	assert.Equal(t, 8, cases["max 8 lowers the floor to 8"].Length)
	assert.Equal(t, 10, cases["max 10 and length 8 becomes 10"].Length, "the floor is the site's max when lower than 12")
	assert.Equal(t, 16, cases["none with max 16"].Length)
	assert.NotContains(t, cases["none with max 16"].Password, "-")
	assert.Equal(t, 30, cases["extended with min 30"].Length)
	assert.Equal(t, 64, cases["64 characters basic"].Length)
	assert.Equal(t, 9, strings.Count(cases["64 characters basic"].Password, "-"), "dashes at 6, 13, …, 62")
	mc := cases["max_consecutive 1"].Password
	for i := 1; i < len(mc); i++ {
		assert.NotEqual(t, mc[i-1], mc[i])
	}

	// The first candidate of the letters-only stream lacks a digit: the value is from a later candidate.
	c := cases["the first candidate lacks a digit"]
	assert.Greater(t, c.Used, 18)
	assert.NotEqual(t, "aAbBcC-dDeEfF-gGhHiI", c.Password)
	// The skipped bytes: 0xff, 0xf8 skipped, 0x00 'a', 0xfa 0xfb skipped, 0x3d (61) '9', 0xfc..0xfe skipped, 0x34 (52) '0'.
	assert.True(t, strings.HasPrefix(cases["bytes from 248 are skipped"].Password, "a90"))
	// Extended: 0xe1 (225) and 0xff skipped, 0x4a (74) '_', 0xe0 (224) is 224 mod 75 = 74 '_', 0x00 'a', …
	ext := cases["extended skips bytes from 225"]
	assert.Equal(t, "__aA0bB1c2dC", ext.Password)
	assert.Equal(t, 14, ext.Used)
}

func TestGenerateLength(t *testing.T) {
	for _, c := range []struct {
		rule contract.GenerateRule
		want int
	}{
		{contract.GenerateRule{Length: 20}, 20},
		{contract.GenerateRule{Length: 8}, 12},
		{contract.GenerateRule{Length: 11}, 12},
		{contract.GenerateRule{Length: 64}, 64},
		{contract.GenerateRule{Length: 20, Max: 10}, 10},
		{contract.GenerateRule{Length: 8, Max: 10}, 10},
		{contract.GenerateRule{Length: 9, Max: 11}, 11},
		{contract.GenerateRule{Length: 8, Max: 9}, 9},
		{contract.GenerateRule{Length: 12, Max: 11}, 11},
		{contract.GenerateRule{Length: 8, Max: 12}, 12},
		{contract.GenerateRule{Length: 8, Max: 8}, 8},
		{contract.GenerateRule{Length: 20, Min: 30}, 30},
		{contract.GenerateRule{Length: 20, Min: 30, Max: 40}, 30},
		{contract.GenerateRule{Length: 50, Min: 30, Max: 40}, 40},
		{contract.GenerateRule{Length: 8, Min: 10, Max: 11}, 11},
		{contract.GenerateRule{Length: 64, Max: 64}, 64},
	} {
		n, err := GenerateLength(c.rule)
		require.NoError(t, err, "%+v", c.rule)
		assert.Equal(t, c.want, n, "%+v", c.rule)
	}
	for _, r := range []contract.GenerateRule{
		{Length: 20, Min: 40, Max: 30},
		{Length: 20, Min: 12, Max: 10},
		{Length: 20, Max: 5}, // a max under 8 never reaches the phone (CheckItem); the floor stays 8
	} {
		_, err := GenerateLength(r)
		require.ErrorIs(t, err, ErrRules, "%+v", r)
	}
}

func TestGenerate(t *testing.T) {
	t.Run("every symbols kind, with crypto/rand", func(t *testing.T) {
		for _, s := range []string{contract.SymbolsNone, contract.SymbolsBasic, contract.SymbolsExtended} {
			for _, n := range []int{8, 12, 20, 64} {
				r := contract.GenerateRule{Length: n, Symbols: s, Max: n}
				v, err := Generate(rand.Reader, r, nil)
				require.NoError(t, err)
				require.Len(t, v, n)
				alphabet, _ := generateAlphabet(s)
				for i, ch := range v {
					if s == contract.SymbolsBasic && i%7 == 6 && i != n-1 {
						assert.Equal(t, '-', ch, "%s/%d: %d", s, n, i)
						continue
					}
					assert.Contains(t, alphabet, string(ch), "%s/%d: %d", s, n, i)
				}
				switch s {
				case contract.SymbolsBasic:
					assert.Contains(t, v, "-", "%s/%d", s, n)
				case contract.SymbolsNone:
					assert.NotContains(t, v, "-", "%s/%d", s, n)
				}
			}
		}
	})
	t.Run("an unknown symbols kind", func(t *testing.T) {
		_, err := Generate(rand.Reader, contract.GenerateRule{Length: 20, Symbols: "emoji"}, nil)
		require.ErrorIs(t, err, ErrRules)
	})
	t.Run("the pattern filters, and only with a match function", func(t *testing.T) {
		r := contract.GenerateRule{Length: 20, Symbols: contract.SymbolsNone, Pattern: "[a-z].*"}
		calls := 0
		v, err := Generate(rand.Reader, r, func(s string) bool { calls++; return s[0] >= 'a' && s[0] <= 'z' })
		require.NoError(t, err)
		assert.True(t, v[0] >= 'a' && v[0] <= 'z')
		assert.Positive(t, calls)
		_, err = Generate(rand.Reader, r, nil)
		require.NoError(t, err, "no match function: the pattern is not checked")
		r.Pattern = ""
		_, err = Generate(rand.Reader, r, func(string) bool { t.Fatal("no pattern: match is not called"); return false })
		require.NoError(t, err)
	})
	t.Run("a pattern nothing matches gives up after the most tries", func(t *testing.T) {
		calls := 0
		_, err := Generate(rand.Reader, contract.GenerateRule{Length: 12, Symbols: contract.SymbolsBasic, Pattern: "x"},
			func(string) bool { calls++; return false })
		require.ErrorIs(t, err, ErrRules)
		// match sees only the candidates that passed the class check: most of the GenerateMaxTries.
		assert.LessOrEqual(t, calls, contract.GenerateMaxTries)
		assert.Greater(t, calls, contract.GenerateMaxTries/2)
	})
	t.Run("an rng that fails", func(t *testing.T) {
		boom := errors.New("boom")
		_, err := Generate(iotest.ErrReader(boom), contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic}, nil)
		require.ErrorIs(t, err, boom)
		_, err = Generate(bytes.NewReader(nil), contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic}, nil)
		require.ErrorIs(t, err, io.EOF)
	})
	t.Run("a reader without ReadByte reads through a buffer", func(t *testing.T) {
		stream := generateStream("default", nil, 4)
		want, _, err := generateOn(stream, contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic})
		require.NoError(t, err)
		got, err := Generate(iotest.OneByteReader(bytes.NewReader(stream)),
			contract.GenerateRule{Length: 20, Symbols: contract.SymbolsBasic}, nil)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})
	t.Run("uniform over the alphabet", func(t *testing.T) {
		counts := map[rune]int{}
		for range 200 {
			v, err := Generate(rand.Reader, contract.GenerateRule{Length: 64, Symbols: contract.SymbolsNone}, nil)
			require.NoError(t, err)
			for _, ch := range v {
				counts[ch]++
			}
		}
		require.Len(t, counts, 62)
		// 12800 characters over 62: about 206 each; a bias of the modulo would be far outside these bounds.
		for ch, n := range counts {
			assert.InDelta(t, 206, n, 80, "%q", ch)
		}
	})
}
