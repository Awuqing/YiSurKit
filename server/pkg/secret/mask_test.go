package secret

import "testing"

func TestDisplayMasks(t *testing.T) {
	for _, v := range [][3]string{{"phone", "19900001234", "199****1234"}, {"phone", "123", "***"}, {"email", "林同学@example.invalid", "林***@example.invalid"}, {"email", "missing", "***"}, {"document", "12345678901234567X", "12********7X"}, {"name", "王先生", "王***"}, {"hidden", "anything", "***"}, {"unexpected", "abc", "***"}, {"", "unchanged", "unchanged"}} {
		if Mask(v[0], v[1]) != v[2] {
			t.Error(v[0])
		}
	}
}
