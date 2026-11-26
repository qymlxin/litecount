package guard

import (
	"net/http"
	"regexp"
	"strings"
)

var botPattern = regexp.MustCompile(`(?i)(?:bot|spider|crawler|slurp|bingpreview|lighthouse|headless|phantomjs|puppeteer|playwright|selenium|webdriver|curl|wget|python|go-http-client|scrapy|httpclient|axios|node-fetch|okhttp|java/|libwww|lwp-|feedfetcher|mediapartners|adsbot|facebookexternalhit|whatsapp|telegrambot|discordbot|slackbot|twitterbot|linkedinbot|applebot|yandex|baiduspider|sogou|bytespider|semrush|ahrefs|mj12bot|dotbot|petalbot|gptbot|claudebot|anthropic-ai|ccbot|uptimerobot|pingdom|statuscake|datadog|prometheus|kuma|monitor|checker|probe|zgrab|masscan|nmap|nikto|sqlmap)`)

// IsBot reports whether the User-Agent belongs to a known crawler, probe, headless browser, or CLI client.
func IsBot(ua string) bool {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return true
	}
	return botPattern.MatchString(trimmed)
}

// IsPrefetch reports whether the request headers indicate a browser prefetch, prerender, or preview request.
func IsPrefetch(h http.Header) bool {
	if h == nil {
		return false
	}
	for _, key := range []string{"Sec-Purpose", "Purpose", "X-Purpose", "X-Moz"} {
		val := strings.ToLower(h.Get(key))
		if val == "" {
			continue
		}
		if strings.Contains(val, "prefetch") || strings.Contains(val, "prerender") || strings.Contains(val, "preview") {
			return true
		}
	}
	return false
}

// SimplifyUA reduces a full User-Agent string into a coarse <browser>/<os> bucket
// so minor browser updates do not inflate UV while preserving basic client distinction.
func SimplifyUA(ua string) string {
	l := strings.ToLower(ua)

	browser := "other"
	switch {
	case strings.Contains(l, "edg/") || strings.Contains(l, "edge/"):
		browser = "edge"
	case strings.Contains(l, "opr/") || strings.Contains(l, "opera"):
		browser = "opera"
	case strings.Contains(l, "firefox/") || strings.Contains(l, "fxios/"):
		browser = "firefox"
	case strings.Contains(l, "chrome/") || strings.Contains(l, "crios/") || strings.Contains(l, "chromium"):
		browser = "chrome"
	case strings.Contains(l, "safari/"):
		browser = "safari"
	}

	osName := "other"
	switch {
	case strings.Contains(l, "iphone") || strings.Contains(l, "ipad") || strings.Contains(l, "ipod") || strings.Contains(l, "cpu os"):
		osName = "ios"
	case strings.Contains(l, "android"):
		osName = "android"
	case strings.Contains(l, "windows"):
		osName = "windows"
	case strings.Contains(l, "mac os x") || strings.Contains(l, "macintosh"):
		osName = "macos"
	case strings.Contains(l, "linux"):
		osName = "linux"
	}

	return browser + "/" + osName
}
