package contract

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDatetime(t *testing.T) {
	plusOne := time.FixedZone("", 3600)
	for raw, want := range map[string]time.Time{
		"2026-12-12T09:00:00+01:00": time.Date(2026, 12, 12, 9, 0, 0, 0, plusOne),
		"2026-12-12T09:00+01:00":    time.Date(2026, 12, 12, 9, 0, 0, 0, plusOne),
		"2026-12-12T08:00:30Z":      time.Date(2026, 12, 12, 8, 0, 30, 0, time.UTC),
		"2026-12-12T08:00Z":         time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
		"2026-03-29T01:59:59-09:30": time.Date(2026, 3, 29, 1, 59, 59, 0, time.FixedZone("", -(9*3600+1800))),
		"2028-02-29T23:59+14:00":    time.Date(2028, 2, 29, 23, 59, 0, 0, time.FixedZone("", 14*3600)),
	} {
		got, err := ParseDatetime(raw)
		require.NoError(t, err, raw)
		assert.True(t, want.Equal(got), "%s: got %v", raw, got)
		_, off := got.Zone()
		_, wantOff := want.Zone()
		assert.Equal(t, wantOff, off, "%s keeps its offset", raw)
		assert.True(t, ValidDatetime(raw), raw)
	}

	assert.True(t, ValidDatetime(""), "an empty value is no value, as for every field")
	for _, raw := range []string{
		" ",
		"2026-12-12",                      // a date only
		"09:00",                           // a time only
		"2026-12-12T09:00",                // no offset: the person's zone would be lost
		"2026-12-12T09:00:00",             // no offset
		"2026-12-12 09:00:00+01:00",       // a space for the T
		"2026-12-12t09:00:00+01:00",       // a lower-case t
		"2026-12-12T09:00:00z",            // a lower-case z
		"2026-12-12T09:00:00.5+01:00",     // a fraction of a second
		"2026-12-12T09:00:00+0100",        // an offset without its colon
		"2026-12-12T09:00:00+01",          // an offset without minutes
		"2026-12-12T9:00:00+01:00",        // one digit of the hour
		"2026-13-12T09:00:00+01:00",       // month 13
		"2026-02-30T09:00:00+01:00",       // February 30
		"2027-02-29T09:00:00+01:00",       // no leap year
		"2026-12-12T24:00:00+01:00",       // hour 24
		"2026-12-12T09:60:00+01:00",       // minute 60
		"2026-12-12T09:00:60+01:00",       // a leap second
		"2026-12-12T09:00:00+25:00",       // an offset out of range
		"2026-12-12T09:00:00+01:00\n",     // a line break after it
		"+2026-12-12T09:00:00+01:00",      // a sign before the year
		"２０２６-12-12T09:00:00+01:00",       // other digits
		"2026-12-12T09:00:00+01:00[CET]",  // a zone name after it
		strings.Repeat("2", 4) + "-12-12", // a date again
	} {
		_, err := ParseDatetime(raw)
		require.Error(t, err, "%q", raw)
		if len(raw) > 5 {
			assert.NotContains(t, err.Error(), raw, "the error never repeats the value")
		}
		assert.False(t, ValidDatetime(raw), "%q", raw)
	}
}

const datetimeFormYAML = `
tab:
  title: {en: Reminders}
  icon: bell
forms:
  new_reminder:
    title: {en: New reminder}
    fields:
      - {key: text, label: {en: Text}, type: text, required: true}
      - {key: when, label: {en: When}, type: datetime, required: true}
`

func TestValidateDatetimeField(t *testing.T) {
	m, err := Parse([]byte(validYAML + datetimeFormYAML))
	require.NoError(t, err)
	assert.Empty(t, Validate(m), "a form may have a datetime field")
	assert.Equal(t, FieldDatetime, m.Forms["new_reminder"].Fields[1].Type)

	setForm(&m, "new_reminder", func(f *Form) { f.Fields[1].Autocomplete = AutocompleteBirthday })
	ps := Validate(m)
	require.Len(t, ps, 1, "problems: %v", ps)
	assert.Equal(t, "form.field.autocomplete", ps[0].Code, "a datetime takes no autofill hint, not even bday")
	assert.Equal(t, "forms.new_reminder.fields[1].autocomplete", ps[0].Field)

	s := validManifest(t)
	s.Setup[0].Type = FieldDatetime
	ps = Validate(s)
	require.Len(t, ps, 1, "problems: %v", ps)
	assert.Equal(t, "setup.type", ps[0].Code, "a setup field is never a datetime")
	assert.Equal(t, "setup[0].type", ps[0].Field)
	assert.Contains(t, ps[0].Message, "form fields only")
}

func TestParseFormStateDatetime(t *testing.T) {
	m, err := Parse([]byte(validYAML + datetimeFormYAML))
	require.NoError(t, err)
	form := m.Forms["new_reminder"]

	st, err := ParseFormState([]byte(`{"values":{"text":"Call the school","when":"2026-12-12T09:00+01:00"}}`), form)
	require.NoError(t, err, "a datetime field may be prefilled, like a text field")
	assert.Equal(t, "2026-12-12T09:00+01:00", st.Values["when"])

	for name, raw := range map[string]string{
		"no offset":   `{"values":{"when":"2026-12-12T09:00"}}`,
		"a date only": `{"values":{"when":"2026-12-12"}}`,
		"words":       `{"values":{"when":"tomorrow"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFormState([]byte(raw), form)
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, TabRuleValue, te.Rule)
			assert.Equal(t, "values.when", te.Path)
		})
	}
	st, err = ParseFormState([]byte(`{"values":{"when":""}}`), form)
	require.NoError(t, err, "an empty prefill is no value")
	assert.Empty(t, st.Values["when"])
}
