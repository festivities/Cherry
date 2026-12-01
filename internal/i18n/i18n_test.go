package i18n

import "testing"

func TestTextAndAccountLang(t *testing.T) {
	if Dict() == nil {
		t.Fatal("data/text_i18n.json does not parse")
	}
	if got := Text("zh-Hant", "Visit your Garden"); got != "拜訪你的庭園" {
		t.Errorf("Text zh-Hant = %q", got)
	}
	for _, c := range [][3]string{{"", "Visit your Garden", "Visit your Garden"}, {"zh-Hant", "Not in the file", "Not in the file"}, {"fr", "Visit your Garden", "Visit your Garden"}} {
		if got := Text(c[0], c[1]); got != c[2] {
			t.Errorf("Text(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	SetAccountLang("9901", "ja")
	SetAccountLang("0", "ja") // an account without an avatar is never recorded
	if AccountLang("9901") != "ja" || AccountLang("0") != "" || AccountLang("9902") != "" {
		t.Errorf("AccountLang = %q %q %q", AccountLang("9901"), AccountLang("0"), AccountLang("9902"))
	}
	SetAccountLang("9901", "")
	if AccountLang("9901") != "" {
		t.Error("English did not clear the language")
	}
	if got := QuestCompleteNotice("zh-Hant", "Visit your Garden", 30); got != "拜訪你的庭園 完成：+30 寶石" {
		t.Errorf("QuestCompleteNotice = %q", got)
	}
	if got := QuestCompleteNotice("", "Visit your Garden", 30); got != "Visit your Garden complete: +30 Gems" {
		t.Errorf("English QuestCompleteNotice = %q", got)
	}
}
