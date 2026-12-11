package sealed

// docs/snippets/sealed-form-vector.json is the vector of sealed form fields for the web app's and the iPhone app's
// tests: the labels of one form field and of the setup field of the same name (known answers), and a value of each,
// sealed by Go to the committed TEST-ONLY key (testdata/test-key.json). TestFormVector checks the file against this
// package. The values are random (RSA-OAEP), so the file is made again only on purpose:
// go test ./pkg/contract/sealed -run TestFormVector -update

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateFormVector = flag.Bool("update", false, "write docs/snippets/sealed-form-vector.json")

const formVectorPath = "../../../docs/snippets/sealed-form-vector.json"

// formBinding is what a form value is sealed for.
type formBinding struct {
	Module  string `json:"module"`
	Account string `json:"account"`
	Person  string `json:"person"`
	Form    string `json:"form"`
	Field   string `json:"field"`
}

// formVector is the content of docs/snippets/sealed-form-vector.json.
type formVector struct {
	Comment string `json:"comment"`
	KeyFile string `json:"key_file"`
	KID     string `json:"kid"`
	formBinding
	Plaintext  string `json:"plaintext"`
	FormLabel  string `json:"form_label"`
	SetupLabel string `json:"setup_label"`
	// Value is sealed with FormLabel; SetupValue, of the same plaintext, with SetupLabel.
	Value      string `json:"value"`
	SetupValue string `json:"setup_value"`
	// NotOpen are bindings Value must not open under: another form, another field of the form.
	NotOpen []formBinding `json:"must_not_open_as"`
}

func TestFormVector(t *testing.T) {
	k, _ := testdataKey(t)
	if *updateFormVector {
		b := formBinding{Module: "notes", Account: "acc_example", Person: "per_example", Form: "site_login", Field: "password"}
		plain := "correct horse battery staple ✓ é"
		value, err := SealForm(k.Public(), []byte(plain), b.Module, b.Account, b.Person, b.Form, b.Field)
		require.NoError(t, err)
		setup, err := Seal(k.Public(), []byte(plain), b.Module, b.Account, b.Person, b.Field)
		require.NoError(t, err)
		vec := formVector{
			Comment: "TEST ONLY. A sealed field of a module form (pkg/contract/sealed: FormLabel, SealForm, OpenForm), " +
				"sealed by Go to the TEST-ONLY key of key_file. value opens with the key's pkcs8 half under form_label " +
				"only; setup_value is the same plaintext under the setup label of the same field, and must not open as " +
				"the form field. Clients check their label against form_label and open value.",
			KeyFile: "pkg/contract/sealed/testdata/test-key.json", KID: k.KID(), formBinding: b, Plaintext: plain,
			FormLabel:  string(FormLabel(b.Module, b.Account, b.Person, b.Form, b.Field, k.KID())),
			SetupLabel: string(Label(b.Module, b.Account, b.Person, b.Field, k.KID())),
			Value:      value, SetupValue: setup,
			NotOpen: []formBinding{
				{Module: b.Module, Account: b.Account, Person: b.Person, Form: "new_note", Field: b.Field},
				{Module: b.Module, Account: b.Account, Person: b.Person, Form: b.Form, Field: "login"},
				{Module: b.Module, Account: b.Account, Person: "per_other", Form: b.Form, Field: b.Field},
			},
		}
		raw, err := json.MarshalIndent(vec, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(formVectorPath, append(raw, '\n'), 0o644)) //nolint:gosec // G306: a published test vector
	}

	raw, err := os.ReadFile(formVectorPath)
	require.NoError(t, err)
	var vec formVector
	require.NoError(t, json.Unmarshal(raw, &vec))
	b := vec.formBinding
	assert.Equal(t, k.KID(), vec.KID)
	assert.Equal(t, string(FormLabel(b.Module, b.Account, b.Person, b.Form, b.Field, vec.KID)), vec.FormLabel)
	assert.Equal(t, string(Label(b.Module, b.Account, b.Person, b.Field, vec.KID)), vec.SetupLabel)
	assert.Equal(t, "fh-sealed-form/v1|notes|acc_example|per_example|site_login|password|test-only-key-1", vec.FormLabel,
		"the known answer the clients compare with")
	assert.True(t, Valid(vec.Value), "a form value has the sealed form the hub checks")

	plain, err := OpenForm(k, vec.Value, b.Module, b.Account, b.Person, b.Form, b.Field)
	require.NoError(t, err)
	assert.Equal(t, vec.Plaintext, string(plain))
	_, err = Open(k, vec.Value, b.Module, b.Account, b.Person, b.Field)
	require.ErrorIs(t, err, ErrOpen, "a form value does not open as the setup field of the same name")
	require.NotEmpty(t, vec.NotOpen)
	for _, o := range vec.NotOpen {
		_, err := OpenForm(k, vec.Value, o.Module, o.Account, o.Person, o.Form, o.Field)
		require.ErrorIs(t, err, ErrOpen, "%+v", o)
	}

	plain, err = Open(k, vec.SetupValue, b.Module, b.Account, b.Person, b.Field)
	require.NoError(t, err)
	assert.Equal(t, vec.Plaintext, string(plain))
	_, err = OpenForm(k, vec.SetupValue, b.Module, b.Account, b.Person, b.Form, b.Field)
	require.ErrorIs(t, err, ErrOpen, "a setup value does not open as a form field")
}

func TestSealFormOpenForm(t *testing.T) {
	value, err := SealForm(testKey.Public(), []byte("hunter2"), "mod", "acc1", "per1", "login", "password")
	require.NoError(t, err)
	assert.True(t, Valid(value))
	plain, err := OpenForm(testKey, value, "mod", "acc1", "per1", "login", "password")
	require.NoError(t, err)
	assert.Equal(t, "hunter2", string(plain))

	for name, args := range map[string][5]string{
		"module":  {"other", "acc1", "per1", "login", "password"},
		"account": {"mod", "acc2", "per1", "login", "password"},
		"person":  {"mod", "acc1", "per2", "login", "password"},
		"form":    {"mod", "acc1", "per1", "signup", "password"},
		"field":   {"mod", "acc1", "per1", "login", "pin"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := OpenForm(testKey, value, args[0], args[1], args[2], args[3], args[4])
			assert.ErrorIs(t, err, ErrOpen)
		})
	}
	_, err = Open(testKey, value, "mod", "acc1", "per1", "password")
	require.ErrorIs(t, err, ErrOpen, "not as a setup field")

	setup, err := Seal(testKey.Public(), []byte("hunter2"), "mod", "acc1", "per1", "password")
	require.NoError(t, err)
	_, err = OpenForm(testKey, setup, "mod", "acc1", "per1", "login", "password")
	require.ErrorIs(t, err, ErrOpen, "a setup value is no form value")

	other, err := NewKeyPair()
	require.NoError(t, err)
	_, err = OpenForm(other, value, "mod", "acc1", "per1", "login", "password")
	require.ErrorIs(t, err, ErrUnknownKey)
}

// TestLabelsStayApart: the setup label is byte for byte what it was, and no form label equals a setup label.
func TestLabelsStayApart(t *testing.T) {
	assert.Equal(t, "fh-sealed/v1|notes|acc_example|per_example|password|test-only-key-1",
		string(Label("notes", "acc_example", "per_example", "password", "test-only-key-1")))
	assert.NotEqual(t, string(Label("m", "a", "p", "f", "k")), string(FormLabel("m", "a", "p", "", "f", "k")))
}
