package itemcode

import "testing"

// TestSpeciesRule: worn items fit one species only, everything else fits both.
func TestSpeciesRule(t *testing.T) {
	for _, c := range []struct {
		code                string
		human, animal, part bool
	}{
		{"CUHA00001", true, false, false}, {"CUEY0000Q", true, false, false}, {"CUTO00001", true, false, false}, {"CUAH004JH", true, false, false},
		{"CAFA0000S", false, true, true}, {"CATL00006", false, true, true}, {"CATO000GR", false, true, false}, {"CASH00001", false, true, false},
		{"RUCH00001", true, true, false}, {"PUPE0000G", true, true, false}, {"SKN001", true, true, false}, {"", true, true, false},
	} {
		if Fits(false, c.code) != c.human || Fits(true, c.code) != c.animal || AnimalPart(c.code) != c.part {
			t.Errorf("%q: human %v, animal %v, part %v", c.code, Fits(false, c.code), Fits(true, c.code), AnimalPart(c.code))
		}
	}
}
