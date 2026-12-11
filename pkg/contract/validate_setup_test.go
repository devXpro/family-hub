package contract

import (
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
	m.Setup[2].Seal = SealDevice
	assert.Empty(t, Validate(m), "a field sealed to the device")
	m.Setup[2].Seal = SealModule
	assert.Empty(t, Validate(m), "the default, named")

	m.Setup[2].Seal = "phone"
	ps := Validate(m)
	require.Len(t, ps, 1)
	assert.Equal(t, "setup.seal", ps[0].Code)
	assert.Equal(t, "setup[2].seal", ps[0].Field)

	m = steppedManifest(t)
	m.Setup[1].Seal = SealDevice
	ps = Validate(m)
	require.Len(t, ps, 1, "only a sealed field names where it is sealed")
	assert.Equal(t, "setup.seal", ps[0].Code)
	assert.Equal(t, "setup[1].seal", ps[0].Field)
}

func TestParseSeal(t *testing.T) {
	yaml := strings.Replace(validYAML, "    type: secret\n", "    type: sealed\n    seal: device\n", 1)
	m, err := Parse([]byte(yaml))
	require.NoError(t, err)
	require.Len(t, m.Setup, 2)
	assert.Equal(t, SealDevice, m.Setup[1].Seal)
	assert.Empty(t, Validate(m))
}
