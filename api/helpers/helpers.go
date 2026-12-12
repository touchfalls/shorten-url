package helpers

import (
	"net/url"
	"strings"
)

func EnforceHTTP(url string) string {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "http://" + url
	}
	return url
}

func RemoveDomainError(rawURL, domain string) bool {
	destination, err := url.Parse(EnforceHTTP(rawURL))
	if err != nil {
		return true
	}
	host := strings.TrimPrefix(strings.ToLower(destination.Hostname()), "www.")
	host = strings.TrimSuffix(host, ".")
	target, err := url.Parse("http://" + domain)
	if err != nil {
		return true
	}
	if !strings.EqualFold(host, target.Hostname()) {
		return true
	}
	if target.Port() != "" {
		return destination.Port() != target.Port()
	}
	return destination.Port() != "" && destination.Port() != "80" && destination.Port() != "443"
}
