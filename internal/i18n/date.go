package i18n

import (
	"fmt"
	"strings"
	"time"
)

// months are the short names of the months, as the browser writes them for the dates the scripts show.
var months = map[string]string{
	"en":    "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec",
	"id":    "Jan Feb Mar Apr Mei Jun Jul Agu Sep Okt Nov Des",
	"de":    "Jan. Feb. März Apr. Mai Juni Juli Aug. Sept. Okt. Nov. Dez.",
	"es":    "ene feb mar abr may jun jul ago sept oct nov dic",
	"fr":    "janv. févr. mars avr. mai juin juil. août sept. oct. nov. déc.",
	"pt-BR": "jan. fev. mar. abr. mai. jun. jul. ago. set. out. nov. dez.",
	"ru":    "янв. февр. мар. апр. мая июн. июл. авг. сент. окт. нояб. дек.",
}

// Date writes the day of a Unix time (UTC) in the language: "28 Dec 2026", "28. Dez. 2026", "2026年12月28日".
func (l Locale) Date(t int64) string {
	y, m, d := time.Unix(t, 0).UTC().Date()
	format := map[string]string{"de": "%d. %s %d", "pt-BR": "%d de %s de %d", "ru": "%d %s %d г."}[l.Code]
	switch {
	case l.Code == "ja" || l.Code == "zh-CN":
		return fmt.Sprintf("%d年%d月%d日", y, int(m), d)
	case format == "":
		format = "%d %s %d"
	}
	names := months[l.Code]
	if names == "" {
		names = months[Default]
	}
	return fmt.Sprintf(format, d, strings.Fields(names)[m-1], y)
}
