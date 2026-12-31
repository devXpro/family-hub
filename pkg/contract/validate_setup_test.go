package contract

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// steppedManifest is validManifest with a person-scoped, stepped setup that has a sealed field.
func steppedManifest(t *testing.T) Manifest {
	t.Helper()
	m := validManifest(t)
	m.SetupScope = SetupScopePerson
	m.PersonDelete = true
	m.SetupSteps = []SetupStep{
		{ID: "login", Note: map[string]string{"en": "Your login.", "ru": "Your login (ru)."}},
		{ID: "confirm"},
	}
	m.Setup = []SetupField{
		{Key: "login", Label: map[string]string{"en": "Login"}, Type: FieldText, Required: true, Step: "login"},
		{Key: "code", Label: map[string]string{"en": "Code"}, Type: FieldText, Required: true, Step: "confirm"},
		{Key: "password", Label: map[string]string{"en": "Password"}, Type: FieldSealed, Step: "confirm"},
	}
	m.SetupErrors = map[string]map[string]string{"invalid_code": {"en": "The code is wrong.", "ru": "The code is wrong (ru)."}}
	return m
}

func TestValidateSetupStepsAccepts(t *testing.T) {
	assert.Empty(t, Validate(steppedManifest(t)))

	m := steppedManifest(t)
	m.SetupScope = SetupScopeAccount
	m.PersonDelete = false
	assert.Empty(t, Validate(m), "an account scope needs no person_delete")

	m = validManifest(t)
	m.Setup[1].Type = FieldSealed
	assert.Empty(t, Validate(m), "a sealed field without steps")
}

func TestValidateSetupStepsRefuses(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"scope", func(m *Manifest) { m.SetupScope = "family" }, "setup.scope", "setup_scope"},
		{"person without person_delete", func(m *Manifest) { m.PersonDelete = false }, "setup.person_delete", "person_delete"},
		{"step id", func(m *Manifest) {
			m.SetupSteps[1].ID = "Confirm"
			m.Setup[1].Step = "Confirm"
			m.Setup[2].Step = "Confirm"
		},
			"setup.steps", "setup_steps[1].id"},
		{"step duplicate", func(m *Manifest) {
			m.SetupSteps[1].ID = "login"
			m.Setup[1].Step = "login"
			m.Setup[2].Step = "login"
		}, "setup.steps", "setup_steps[1].id"},
		{"note without en", func(m *Manifest) { m.SetupSteps[0].Note = map[string]string{"ru": "Login (ru)"} }, "setup.steps", "setup_steps[0].note"},
		{"note too long", func(m *Manifest) { m.SetupSteps[0].Note["ru"] = strings.Repeat("é", MaxSetupTextRunes+1) },
			"setup.steps", "setup_steps[0].note.ru"},
		{"field without step", func(m *Manifest) { m.Setup[0].Step = "" }, "setup.step", "setup[0].step"},
		{"field with an unknown step", func(m *Manifest) { m.Setup[2].Step = "password" }, "setup.step", "setup[2].step"},
		{"step without setup_steps", func(m *Manifest) {
			m.SetupSteps = nil
			m.Setup = m.Setup[:1]
		}, "setup.step", "setup[0].step"},
		{"error code", func(m *Manifest) { m.SetupErrors["Bad-Code"] = map[string]string{"en": "x"} }, "setup.errors", "setup_errors.Bad-Code"},
		{"error text without en", func(m *Manifest) { m.SetupErrors["invalid_code"] = map[string]string{"ru": "x"} },
			"setup.errors", "setup_errors.invalid_code"},
		{"error text too long", func(m *Manifest) { m.SetupErrors["invalid_code"]["en"] = strings.Repeat("x", MaxSetupTextRunes+1) },
			"setup.errors", "setup_errors.invalid_code.en"},
		{"field type", func(m *Manifest) { m.Setup[2].Type = "sealed2" }, "setup.type", "setup[2].type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := steppedManifest(t)
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}
}

func TestParseSteppedSetup(t *testing.T) {
	m, err := Parse([]byte(validYAML + `
person_delete: true
setup_scope: person
setup_steps:
  - id: login
    note: {en: Your login., ru: Your login (ru).}
setup_errors:
  invalid_credentials: {en: Wrong login or password.}
`))
	require.NoError(t, err)
	assert.Equal(t, SetupScopePerson, m.SetupScope)
	require.Len(t, m.SetupSteps, 1)
	assert.Equal(t, "Your login (ru).", m.SetupSteps[0].Note["ru"])
	assert.Equal(t, "Wrong login or password.", m.SetupErrors["invalid_credentials"]["en"])
}

func TestValidateSeal(t *testing.T) {
	m := steppedManifest(t)
	m.Setup[2].Seal = SealModule
	assert.Empty(t, Validate(m), "the default, named")

	for _, tt := range []struct {
		name, seal string
		field      int
	}{
		{"an unknown target", "phone", 2},
		{"the device in a setup: only a form may", SealDevice, 2},
		{"a target on a text field", SealModule, 1},
	} {
		m := steppedManifest(t)
		m.Setup[tt.field].Seal = tt.seal
		ps := Validate(m)
		require.Len(t, ps, 1, tt.name)
		assert.Equal(t, "setup.seal", ps[0].Code, tt.name)
		assert.Equal(t, fmt.Sprintf("setup[%d].seal", tt.field), ps[0].Field, tt.name)
	}
}

func TestParseSeal(t *testing.T) {
	yaml := strings.Replace(validYAML, "    type: secret\n", "    type: sealed\n    seal: module\n", 1)
	m, err := Parse([]byte(yaml))
	require.NoError(t, err)
	require.Len(t, m.Setup, 2)
	assert.Equal(t, SealModule, m.Setup[1].Seal)
	assert.Empty(t, Validate(m))
}

// codeManifest is steppedManifest with a third step that only shows a code: a code typed on another device.
func codeManifest(t *testing.T) Manifest {
	t.Helper()
	m := steppedManifest(t)
	m.SetupSteps = append(m.SetupSteps, SetupStep{ID: "link", Note: map[string]string{"en": "Type the code on your other device."}})
	m.Setup = append(m.Setup, SetupField{Key: "pairing", Label: map[string]string{"en": "Pairing code"}, Type: FieldCode,
		Step: "link", Help: map[string]string{"en": "It changes every minute."}})
	return m
}

func TestValidateSetupCodeAccepts(t *testing.T) {
	assert.Empty(t, Validate(codeManifest(t)), "a step of only code fields")

	m := codeManifest(t)
	m.Setup[3].Step = "confirm"
	assert.Empty(t, Validate(m), "a code next to fields the person types")

	m = codeManifest(t)
	m.SetupScope, m.PersonDelete = SetupScopeAccount, false
	assert.Empty(t, Validate(m), "an account-scoped setup")
}

func TestValidateSetupCodeRefuses(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"without setup_steps", func(m *Manifest) {
			m.SetupSteps = nil
			m.Setup = []SetupField{{Key: "phone", Label: map[string]string{"en": "Phone"}, Type: FieldText},
				{Key: "pairing", Label: map[string]string{"en": "Code"}, Type: FieldCode}}
		}, "setup.code", "setup[1].type"},
		{"required", func(m *Manifest) { m.Setup[3].Required = true }, "setup.code", "setup[3].required"},
		{"a one-time-code hint", func(m *Manifest) { m.Setup[3].Autocomplete = AutocompleteOneTimeCode }, "setup.code",
			"setup[3].autocomplete"},
		{"a password hint", func(m *Manifest) { m.Setup[3].Autocomplete = AutocompleteCurrentPassword }, "setup.code",
			"setup[3].autocomplete"},
		{"a seal", func(m *Manifest) { m.Setup[3].Seal = SealModule }, "setup.seal", "setup[3].seal"},
		{"scan", func(m *Manifest) { m.Setup[3].Scan = ScanQR }, "setup.field", "setup[3]"},
		{"pins", func(m *Manifest) { m.Setup[3].Pins = PinsReceiver }, "setup.field", "setup[3]"},
		{"options", func(m *Manifest) {
			m.Setup[3].Options = []FieldOption{{ID: "a", Label: map[string]string{"en": "A"}}}
		}, "setup.field", "setup[3]"},
		{"without a step", func(m *Manifest) { m.Setup[3].Step = "" }, "setup.step", "setup[3].step"},
		{"without a label", func(m *Manifest) { m.Setup[3].Label = map[string]string{"ru": "Code (ru)"} }, "setup.label",
			"setup[3].label"},
		{"codes alone", func(m *Manifest) {
			m.SetupSteps = m.SetupSteps[2:]
			m.Setup = m.Setup[3:]
		}, "setup.code", "setup"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := codeManifest(t)
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}
}

func TestValidateFormRefusesCode(t *testing.T) {
	m := newFieldsManifest(t)
	setForm(&m, "edit_note", func(f *Form) { f.Fields[1].Type = FieldCode })
	ps := Validate(m)
	require.Len(t, ps, 1, "%v", ps)
	assert.Equal(t, "form.field.type", ps[0].Code)
	assert.Equal(t, "forms.edit_note.fields[1].type", ps[0].Field)
	assert.Contains(t, ps[0].Message, "setup fields only")
}

func TestParseSetupCode(t *testing.T) {
	m, err := Parse([]byte(validYAML + `
setup_steps:
  - id: login
  - id: link
    note: {en: Type the code on your other device.}
`))
	require.NoError(t, err)
	for i := range m.Setup {
		m.Setup[i].Step = "login"
	}
	m.Setup = append(m.Setup, SetupField{Key: "pairing", Label: map[string]string{"en": "Code"}, Type: "code",
		Step: "link"})
	assert.Empty(t, Validate(m))
	assert.Equal(t, FieldCode, m.Setup[2].Type)
}

func TestValidSetupCode(t *testing.T) {
	for _, ok := range []string{"A", "7", "AB12-CD34", "123-456", strings.Repeat("Z", SetupCodeMax)} {
		assert.True(t, ValidSetupCode(ok), ok)
	}
	for _, bad := range []string{"", "-A", "A-", "ab12", "AB 12", "AB_12", "АБ", "A\n", strings.Repeat("Z", SetupCodeMax+1),
		"<b>1</b>"} {
		assert.False(t, ValidSetupCode(bad), bad)
	}
}
