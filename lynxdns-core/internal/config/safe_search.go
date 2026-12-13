package config

import (
	"fmt"
	"strings"
)

type engineMask uint8

const (
	engineGoogle engineMask = 1 << iota
	engineBing
	engineDuck
	engineEcosia
	enginePixabay
	engineYandex
	engineYouTube
)

var searchProviders = map[string]engineMask{
	"google": engineGoogle, "bing": engineBing, "duckduckgo": engineDuck, "ecosia": engineEcosia,
	"pixabay": enginePixabay, "yandex": engineYandex, "youtube": engineYouTube,
}

func searchMask(names []string) (engineMask, error) {
	var mask engineMask
	for _, name := range names {
		bit := searchProviders[name]
		if bit == 0 || mask&bit != 0 {
			return 0, fmt.Errorf("unknown or duplicate search provider %q", name)
		}
		mask |= bit
	}
	return mask, nil
}
func searchDomains(prefix, suffixes string) map[string]bool {
	m := map[string]bool{}
	for _, suffix := range strings.Fields(suffixes) {
		m[prefix+"."+suffix] = true
	}
	return m
}

// Enumerate public search hosts. Do not redirect unrelated hosts such as
// accounts.google.com or a user-controlled google.* name.
var googleSearch = searchDomains("google", `
com ad ae com.af com.ag com.ai am co.ao com.ar as at com.au az ba com.bd be bf bg com.bh
bi bj com.bn com.bo com.br bs co.bw by com.bz ca cd cf cg ch com.cu cv ci co.ck cl cm cn
com.co co.cr com.cy cz de dj dk dm com.do dz com.ec ee com.eg es com.et fi com.fj fm fr
ga ge gg com.gh com.gi gl gm gr com.gt gy com.hk hn hr ht hu co.id ie co.il im co.in
iq is it je com.jm jo co.jp co.ke com.kh ki kg co.kr com.kw kz la com.lb li lk co.ls lt
lu lv com.ly co.ma md me mg mk ml com.mm mn ms com.mt mu mv mw com.mx com.my co.mz com.na
com.ng com.ni ne nl no com.np nr nu co.nz com.om com.pa com.pe com.pg com.ph com.pk pl
pn com.pr ps pt com.py com.qa ro ru rw com.sa com.sb sc se com.sg sh si sk com.sl sn so
sm sr st com.sv td tg co.th com.tj tk tl tm tn to com.tr tt com.tw co.tz com.ua co.ug
co.uk com.uy co.uz com.vc co.ve co.vi com.vn vu ws rs co.za co.zm co.zw cat`)
var yandexSearch = searchDomains("yandex", `az by co.il com.am com.ge com.ru com.tr com de ee eu fi fr kz kg lt lv md net org pl ru tj tm uz ua`)

func (m engineMask) target(host string) string {
	base := strings.TrimPrefix(host, "www.")
	switch {
	case m&engineGoogle != 0 && googleSearch[base]:
		return "forcesafesearch.google.com."
	case m&engineBing != 0 && (base == "bing.com" || host == "edgeservices.bing.com"):
		return "strict.bing.com."
	case m&engineDuck != 0 && (base == "duckduckgo.com" || host == "start.duckduckgo.com"):
		return "safe.duckduckgo.com."
	case m&engineEcosia != 0 && base == "ecosia.org":
		return "strict-safe-search.ecosia.org."
	case m&enginePixabay != 0 && base == "pixabay.com":
		return "safesearch.pixabay.com."
	case m&engineYandex != 0 && (yandexSearch[base] || base == "ya.ru" || base == "xn--d1acpjx3f.xn--p1ai"):
		return "213.180.193.56"
	case m&engineYouTube != 0:
		switch host {
		case "www.youtube.com", "m.youtube.com", "youtubei.googleapis.com", "youtube.googleapis.com", "www.youtube-nocookie.com", "youtube.com":
			return "restrictmoderate.youtube.com."
		}
	}
	return ""
}
