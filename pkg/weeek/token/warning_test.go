package token

import "testing"

// The warning texts are fixed data, word for word the texts of the token
// spec, "Предупреждение «от имени создателя токена»".
func TestWarning_TextsAreFixedAndLanguageFollowsTheInterface(t *testing.T) {
	const ru = "Операции записи в WEEEK выполняются от имени создателя токена и с его правами. Доски и проекты, недоступные ему, не видны. После сохранения токен не показывается: чтобы сменить его, введите новый."
	const en = "Write operations in WEEEK are performed on behalf of the token's creator and with their permissions. Boards and projects the creator cannot access are not visible. The token is not shown after it is saved: to change it, enter a new one."
	if WarningRU != ru || WarningEN != en {
		t.Fatal("a warning text differs from the spec")
	}
	for lang, want := range map[string]string{
		"":      en,
		"en":    en,
		"en-US": en,
		"de":    en,
		"ru":    ru,
		"RU":    ru,
		"ru-RU": ru,
		" ru ":  ru,
	} {
		if got := Warning(lang); got != want {
			t.Errorf("Warning(%q) is not the expected text", lang)
		}
	}
}
