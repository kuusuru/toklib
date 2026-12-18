package main

import (
	"bytes"
	"errors"
	"net/http"
)

var ErrSoftBlocked = errors.New("upstream soft-blocked (challenge or login wall)")

var softBlockMarkers = [][]byte{
	[]byte("wafchallengeid"), []byte("waforiginalreid"), []byte("slardar_us_waf"), []byte("slardarwaf"),
	[]byte("_wafchallengeid"), []byte("tiktok-verify"), []byte("verify to continue"), []byte("secsdk-captcha"),
	[]byte("captcha-verify"), []byte("access denied"), []byte("unusual traffic"),
	[]byte(`"status_code":10201`), []byte(`"statuscode":10201`), []byte("missing required fields"),
}

func HasSSRData(body []byte) bool {
	return bytes.Contains(body, []byte("__UNIVERSAL_DATA_FOR_REHYDRATION__")) || bytes.Contains(body, []byte("SIGI_STATE"))
}

// IsSoftBlock classifies an upstream response. HTTP 200 is not trusted: challenge pages arrive as 200.
func IsSoftBlock(status int, body []byte) (bool, string) {
	if status == http.StatusTooManyRequests {
		return true, "http 429"
	}
	if status == http.StatusForbidden || status == http.StatusServiceUnavailable {
		return true, "http " + http.StatusText(status)
	}
	low := bytes.ToLower(body)
	if len(bytes.TrimSpace(body)) == 0 && status >= 200 && status < 300 {
		return true, "empty 2xx body"
	}
	for _, m := range softBlockMarkers {
		if bytes.Contains(low, m) {
			if HasSSRData(body) && !bytes.Contains(m, []byte("waf")) {
				continue
			}
			return true, "marker:" + string(m)
		}
	}
	if len(low) < 12000 && bytes.Contains(low, []byte("please wait")) && !HasSSRData(body) {
		return true, "marker:please wait"
	}
	if status >= 400 {
		return true, "http error"
	}
	return false, ""
}
