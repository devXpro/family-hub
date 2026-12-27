package tunnels

import (
	"fmt"
	"time"

	"github.com/devXpro/family-hub/internal/notify"
)

// alertTexts are the words of a family's tunnel push in one language. since and back take the clock time (15:04,
// Europe/Warsaw), which the templates join to the word before it with a no-break space.
type alertTexts struct {
	downTitle, backTitle string
	since                string // the router has not answered since %s
	heldLong, directLong string // what the services do meanwhile
	heldShort            string // the same, short, in the day's last alert
	directShort          string //
	back                 string // the traffic goes through the router again since %s
	muted                string // the day's last alert: the next ones come tomorrow
}

// familyAlertLang is the language of familyText's Title and Body; familyAlertTexts has the others.
const familyAlertLang = "en"

// familyAlertTexts are the tunnel pushes in the hub's languages (the web app's 14), by BCP 47 tag.
//
//nolint:misspell // translations: misspell knows English only
var familyAlertTexts = map[string]alertTexts{
	"en": {downTitle: "The tunnel is down", backTitle: "The tunnel works again",
		since: "Your router hasn't answered since\u00a0%s.", heldLong: "Services wait for the tunnel to come back.",
		directLong: "Until it's back, services go direct from the server.", heldShort: "Services wait.",
		directShort: "Services go direct.", back: "Traffic goes through your router again since\u00a0%s.",
		muted: "Many drops today: the next alerts come tomorrow."},
	"ru": {downTitle: "Туннель не работает", backTitle: "Туннель снова работает",
		since: "Роутер не отвечает с\u00a0%s.", heldLong: "Сервисы ждут, пока туннель вернётся.",
		directLong: "Пока туннель не вернётся, сервисы идут напрямую с сервера.", heldShort: "Сервисы ждут.",
		directShort: "Сервисы идут напрямую.", back: "Трафик снова идёт через ваш роутер с\u00a0%s.",
		muted: "Сегодня много обрывов: следующие оповещения — завтра."},
	"uk": {downTitle: "Тунель не працює", backTitle: "Тунель знову працює",
		since: "Роутер не відповідає з\u00a0%s.", heldLong: "Сервіси чекають, поки тунель повернеться.",
		directLong: "Поки тунель не повернеться, сервіси йдуть напряму з сервера.", heldShort: "Сервіси чекають.",
		directShort: "Сервіси йдуть напряму.", back: "Трафік знову йде через ваш роутер з\u00a0%s.",
		muted: "Сьогодні багато обривів: наступні сповіщення — завтра."},
	"pl": {downTitle: "Tunel nie działa", backTitle: "Tunel znowu działa",
		since: "Router nie odpowiada od\u00a0%s.", heldLong: "Usługi czekają, aż tunel wróci.",
		directLong: "Dopóki tunel nie wróci, usługi łączą się bezpośrednio z serwera.", heldShort: "Usługi czekają.",
		directShort: "Usługi łączą się bezpośrednio.", back: "Ruch znowu idzie przez router od\u00a0%s.",
		muted: "Dziś było wiele przerw: kolejne powiadomienia jutro."},
	"de": {downTitle: "Der Tunnel funktioniert nicht", backTitle: "Der Tunnel funktioniert wieder",
		since: "Dein Router antwortet seit\u00a0%s nicht.", heldLong: "Die Dienste warten, bis der Tunnel zurück ist.",
		directLong: "Bis er zurück ist, gehen die Dienste direkt vom Server ins Netz.", heldShort: "Die Dienste warten.",
		directShort: "Die Dienste gehen direkt ins Netz.", back: "Der Verkehr läuft seit\u00a0%s wieder über deinen Router.",
		muted: "Heute gab es viele Abbrüche: Die nächsten Meldungen kommen morgen."},
	"fr": {downTitle: "Le tunnel ne fonctionne pas", backTitle: "Le tunnel fonctionne à nouveau",
		since: "Votre routeur ne répond plus depuis\u00a0%s.", heldLong: "Les services attendent le retour du tunnel.",
		directLong: "En attendant son retour, les services passent directement par le serveur.",
		heldShort:  "Les services attendent.", directShort: "Les services passent en direct.",
		back:  "Le trafic passe à nouveau par votre routeur depuis\u00a0%s.",
		muted: "Beaucoup de coupures aujourd’hui\u00a0: les prochaines alertes arriveront demain."},
	"es": {downTitle: "El túnel no funciona", backTitle: "El túnel vuelve a funcionar",
		since: "Tu router no responde desde las\u00a0%s.", heldLong: "Los servicios esperan a que vuelva el túnel.",
		directLong: "Hasta que vuelva, los servicios salen directamente desde el servidor.",
		heldShort:  "Los servicios esperan.", directShort: "Los servicios salen directamente.",
		back:  "El tráfico vuelve a pasar por tu router desde las\u00a0%s.",
		muted: "Hoy hubo muchos cortes: los próximos avisos llegarán mañana."},
	"it": {downTitle: "Il tunnel non funziona", backTitle: "Il tunnel funziona di nuovo",
		since: "Il tuo router non risponde dalle\u00a0%s.", heldLong: "I servizi aspettano che il tunnel torni.",
		directLong: "Finché non torna, i servizi escono direttamente dal server.", heldShort: "I servizi aspettano.",
		directShort: "I servizi escono direttamente.", back: "Il traffico passa di nuovo dal tuo router dalle\u00a0%s.",
		muted: "Oggi ci sono state molte interruzioni: i prossimi avvisi arriveranno domani."},
	"nl": {downTitle: "De tunnel werkt niet", backTitle: "De tunnel werkt weer",
		since: "Je router reageert niet sinds\u00a0%s.", heldLong: "De diensten wachten tot de tunnel terug is.",
		directLong: "Tot hij terug is, gaan de diensten rechtstreeks vanaf de server.", heldShort: "De diensten wachten.",
		directShort: "De diensten gaan rechtstreeks.", back: "Het verkeer gaat sinds\u00a0%s weer via je router.",
		muted: "Vandaag veel onderbrekingen: de volgende meldingen komen morgen."},
	"pt-BR": {downTitle: "O túnel não está funcionando", backTitle: "O túnel voltou a funcionar",
		since: "Seu roteador não responde desde as\u00a0%s.", heldLong: "Os serviços aguardam o túnel voltar.",
		directLong: "Até ele voltar, os serviços saem direto do servidor.", heldShort: "Os serviços aguardam.",
		directShort: "Os serviços saem direto.", back: "O tráfego volta a passar pelo seu roteador desde as\u00a0%s.",
		muted: "Muitas quedas hoje: os próximos alertas chegam amanhã."},
	"tr": {downTitle: "Tünel çalışmıyor", backTitle: "Tünel yeniden çalışıyor",
		since: "Yönlendiriciniz saat\u00a0%s itibarıyla yanıt vermiyor.", heldLong: "Hizmetler tünelin geri gelmesini bekliyor.",
		directLong: "Tünel geri gelene kadar hizmetler doğrudan sunucudan çıkıyor.", heldShort: "Hizmetler bekliyor.",
		directShort: "Hizmetler doğrudan çıkıyor.", back: "Trafik saat\u00a0%s itibarıyla yeniden yönlendiriciniz üzerinden geçiyor.",
		muted: "Bugün çok sayıda kesinti oldu: sonraki uyarılar yarın gelecek."},
	"ar": {downTitle: "النفق لا يعمل", backTitle: "عاد النفق إلى العمل",
		since: "لا يستجيب جهاز التوجيه منذ\u00a0%s.", heldLong: "تنتظر الخدمات عودة النفق.",
		directLong: "إلى أن يعود، تتصل الخدمات مباشرة من الخادم.", heldShort: "تنتظر الخدمات.",
		directShort: "تتصل الخدمات مباشرة.", back: "تمر حركة البيانات عبر جهاز التوجيه مجددًا منذ\u00a0%s.",
		muted: "انقطاعات كثيرة اليوم: ستصل التنبيهات التالية غدًا."},
	"zh-Hans": {downTitle: "隧道无法使用", backTitle: "隧道已恢复",
		since: "你的路由器自\u00a0%s\u00a0起没有响应。", heldLong: "服务正在等待隧道恢复。",
		directLong: "在隧道恢复之前，服务直接从服务器连接。", heldShort: "服务正在等待。",
		directShort: "服务直接连接。", back: "自\u00a0%s\u00a0起，流量重新经过你的路由器。",
		muted: "今天断线次数较多：后续提醒将在明天发送。"},
	"zh-Hant": {downTitle: "隧道無法使用", backTitle: "隧道已恢復",
		since: "你的路由器自\u00a0%s\u00a0起沒有回應。", heldLong: "服務正在等待隧道恢復。",
		directLong: "在隧道恢復之前，服務直接從伺服器連線。", heldShort: "服務正在等待。",
		directShort: "服務直接連線。", back: "自\u00a0%s\u00a0起，流量重新經過你的路由器。",
		muted: "今天斷線次數較多：後續提醒將於明天傳送。"},
}

// render is the push of an incident in w's words: its title and body, at the clock time of zone.
func (w alertTexts) render(inc Incident, restored, last bool, zone *time.Location) notify.HubText {
	var t notify.HubText
	switch {
	case restored:
		t = notify.HubText{Title: w.backTitle, Body: fmt.Sprintf(w.back, clock(*inc.RecoveredAt, zone))}
	case inc.Blocked:
		t = notify.HubText{Title: w.downTitle, Body: fmt.Sprintf(w.since, clock(inc.Since, zone)) + " " + w.heldLong}
		if last {
			t.Body = fmt.Sprintf(w.since, clock(inc.Since, zone)) + " " + w.heldShort
		}
	default:
		t = notify.HubText{Title: w.downTitle, Body: fmt.Sprintf(w.since, clock(inc.Since, zone)) + " " + w.directLong}
		if last {
			t.Body = fmt.Sprintf(w.since, clock(inc.Since, zone)) + " " + w.directShort
		}
	}
	if last {
		t.Body += " " + w.muted
	}
	return t
}

// clock is a time of the day in a family's push: the clock of zone (Europe/Warsaw), as on the person's lock screen.
func clock(t time.Time, zone *time.Location) string { return t.In(zone).Format("15:04") }
