package token

import "strings"

// The warning shown beside the token field whenever it is visible (first
// entry and replacement). The texts are fixed DATA of the package: the studio
// screen and the CLI take them from here and never rephrase them (token spec,
// "Предупреждение «от имени создателя токена»").
const (
	// WarningRU is the Russian text, for a localised interface.
	WarningRU = "Операции записи в WEEEK выполняются от имени создателя токена и с его правами. Доски и проекты, недоступные ему, не видны. После сохранения токен не показывается: чтобы сменить его, введите новый."
	// WarningEN is the English text; the CLI prints it when it takes a token.
	WarningEN = "Write operations in WEEEK are performed on behalf of the token's creator and with their permissions. Boards and projects the creator cannot access are not visible. The token is not shown after it is saved: to change it, enter a new one."
)

// Warning returns the warning for an interface language tag: Russian for
// "ru" and "ru-*", English for everything else (the studio interface is
// English today).
func Warning(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	if l == "ru" || strings.HasPrefix(l, "ru-") || strings.HasPrefix(l, "ru_") {
		return WarningRU
	}
	return WarningEN
}
