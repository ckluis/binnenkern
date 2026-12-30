package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Issuer verification is delegated to the tenant's token introspection endpoint.
// Provider claims identify a subject, never a local role or a record grant.
type Federation struct {
	Endpoint, Issuer, Audience, ClientID, ClientSecret, RequiredACR string
	Client                                                          *http.Client `json:"-"`
}
type subjectKey struct{}

func (a *Engine) checkDirectory() error {
	p := a.opt.Federation
	subjects := map[string]bool{}
	for _, id := range a.opt.Identities {
		if id.Subject == "" {
			continue
		}
		if p == nil || id.Secret != "" || subjects[id.Subject] {
			return fmt.Errorf("ambiguous federated identity")
		}
		subjects[id.Subject] = true
	}
	if p == nil {
		return nil
	}
	u, e := url.Parse(p.Endpoint)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || p.ClientID == "" || p.ClientSecret == "" || p.Issuer == "" || p.Audience == "" || len(subjects) == 0 && !a.opt.Accounts || a.opt.Tenant == "" || a.opt.ReaderToken != "" {
		return fmt.Errorf("incomplete tenant identity provider")
	}
	for _, id := range a.opt.Identities {
		if id.Subject == "" {
			return fmt.Errorf("dedicate bearer credentials to federated subjects")
		}
	}
	return nil
}
func (a *Engine) federate(r *http.Request) (*http.Request, error) {
	p := a.opt.Federation
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if p == nil || !ok {
		return r, nil
	}
	if token == "" || len(token) > 8192 {
		return nil, forbidden
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", p.Endpoint, strings.NewReader(url.Values{"token": {token}, "token_type_hint": {"access_token"}}.Encode()))
	if e != nil {
		return nil, forbidden
	}
	req.SetBasicAuth(p.ClientID, p.ClientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if p.Client != nil {
		client.Transport = p.Client.Transport
	}
	res, e := client.Do(req)
	if e != nil {
		return nil, forbidden
	}
	defer res.Body.Close()
	var t struct {
		Active                bool
		Sub, Iss, Tenant, ACR string
		Exp, Nbf              int64
		Aud                   json.RawMessage
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil || len(b) > 65536 || res.StatusCode != 200 || json.Unmarshal(b, &t) != nil || !t.Active || t.Sub == "" || t.Iss != p.Issuer || t.Tenant != a.opt.Tenant || t.Exp <= time.Now().Unix() || t.Nbf > time.Now().Unix() || p.RequiredACR != "" && t.ACR != p.RequiredACR {
		return nil, forbidden
	}
	var one string
	var many []string
	if json.Unmarshal(t.Aud, &one) == nil {
		many = []string{one}
	} else if json.Unmarshal(t.Aud, &many) != nil {
		return nil, forbidden
	}
	if !slices.Contains(many, p.Audience) {
		return nil, forbidden
	}
	return r.WithContext(context.WithValue(r.Context(), subjectKey{}, t.Sub)), nil
}

// Fleet accepts explicit hosts only. One database-backed engine per deployment.
func Fleet(hosts map[string]*Engine) (http.Handler, error) {
	if len(hosts) == 0 {
		return nil, fmt.Errorf("empty tenant directory")
	}
	routes := map[string]http.Handler{}
	tenants := map[string]bool{}
	for host, a := range hosts {
		if a == nil || a.db == nil || a.opt.Tenant == "" || tenants[a.opt.Tenant] || host == "" || host != strings.ToLower(host) || strings.ContainsAny(host, "/: @*") {
			return nil, fmt.Errorf("invalid or duplicate tenant binding")
		}
		tenants[a.opt.Tenant] = true
		tenant := a.Handler()
		routes[host] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, ok := r.Context().Value(fleetKey{}).(*fleetCall); ok {
				c.Err = a.operate(r.Context(), c)
				return
			}
			tenant.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.URL.Hostname())
		if host == "" {
			host = strings.ToLower(strings.Split(r.Host, ":")[0])
		}
		if host != strings.ToLower(strings.Split(r.Host, ":")[0]) || routes[host] == nil {
			http.NotFound(w, r)
			return
		}
		// The answer of an identity provider comes from another site.
		answer := hosts[host].takesAnswers(r) || hosts[host].takesSupportKey(r)
		if origin := r.Header.Get("Origin"); !answer && origin != "" && origin != "https://"+r.Host && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		req := r.Clone(r.Context())
		req.Host = "localhost"
		if answer {
			req.Header.Del("Origin")
		} else if r.Header.Get("Origin") != "" {
			scheme, _, _ := strings.Cut(r.Header.Get("Origin"), ":")
			req.Header.Set("Origin", scheme+"://localhost")
		}
		routes[host].ServeHTTP(w, req)
	}), nil
}
