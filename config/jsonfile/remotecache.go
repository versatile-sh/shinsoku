package jsonfile

import (
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

var remoteCacheKeys = []string{"enabled", "signature", "preflight", "timeout", "uploadTimeout", "apiUrl", "loginUrl", "teamId", "teamSlug"}

const remoteCacheFix = "remoteCache takes enabled, signature and preflight (true or false), timeout and uploadTimeout (whole seconds), apiUrl, loginUrl, teamId and teamSlug"

func remoteCacheOf(raw json.RawMessage) (*port.RemoteCache, []string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	fields, _, err := object(raw, "remoteCache", remoteCacheKeys, remoteCacheFix)
	if err != nil {
		return nil, nil, err
	}
	rc := &port.RemoteCache{}
	for key, into := range map[string]**bool{"enabled": &rc.Enabled, "signature": &rc.Signature, "preflight": &rc.Preflight} {
		if err := decode(fields[key], into, "remoteCache "+key, "true or false"); err != nil {
			return nil, nil, err
		}
	}
	for key, into := range map[string]*time.Duration{"timeout": &rc.Timeout, "uploadTimeout": &rc.UploadTimeout} {
		var n int64
		if err := decode(fields[key], &n, "remoteCache "+key, "a whole number of seconds"); err != nil {
			return nil, nil, err
		}
		if n < 0 {
			return nil, nil, fmt.Errorf("remoteCache %s is %d (fix: a whole number of seconds, 0 for the default)", key, n)
		}
		*into = time.Duration(n) * time.Second
	}
	for key, into := range map[string]*string{"apiUrl": &rc.APIURL, "loginUrl": &rc.LoginURL, "teamId": &rc.TeamID, "teamSlug": &rc.TeamSlug} {
		if err := decode(fields[key], into, "remoteCache "+key, "a string"); err != nil {
			return nil, nil, err
		}
	}
	for key, v := range map[string]string{"apiUrl": rc.APIURL, "loginUrl": rc.LoginURL} {
		if u, err := url.Parse(v); v != "" && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "") {
			return nil, nil, fmt.Errorf("remoteCache %s %q is not an http or https URL", key, v)
		}
	}
	var notes []string
	if rc.LoginURL != "" {
		notes = append(notes, "key remoteCache loginUrl is ignored: shinsoku login reads a token and opens no login page")
	}
	return rc, notes, nil
}

func remoteCacheDoc(rc port.RemoteCache) ordered {
	var doc ordered
	for _, f := range []struct {
		key string
		on  *bool
	}{{"enabled", rc.Enabled}, {"signature", rc.Signature}, {"preflight", rc.Preflight}} {
		if f.on != nil {
			doc = append(doc, pair{f.key, *f.on})
		}
	}
	for _, f := range []struct {
		key string
		d   time.Duration
	}{{"timeout", rc.Timeout}, {"uploadTimeout", rc.UploadTimeout}} {
		if f.d > 0 {
			doc = append(doc, pair{f.key, int64(f.d / time.Second)})
		}
	}
	for _, f := range [][2]string{{"apiUrl", rc.APIURL}, {"loginUrl", rc.LoginURL}, {"teamId", rc.TeamID}, {"teamSlug", rc.TeamSlug}} {
		if f[1] != "" {
			doc = append(doc, pair{f[0], f[1]})
		}
	}
	return doc
}
