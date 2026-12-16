package codingagentkeys

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	openapi "github.com/go-openapi/runtime/client"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"golang.org/x/sync/singleflight"
	"k8s.io/apimachinery/pkg/util/cache"
)

const (
	stackURLTTL       = 5 * time.Minute
	accessTokenHeader = "X-Access-Token"
)

// NewHTTPClient returns the issuer client. Only same-origin redirects are followed.
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		origin := via[0].URL
		if req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("coding agent keys: stopped after 10 redirects")
		}
		return nil
	}}
}

// CloudIssuer locates each stack and exchanges the plugin's own Cloud credential.
func CloudIssuer(gcomRoot, gcomToken string, exchange authn.TokenExchangeConfig, client *http.Client) (Issuer, error) {
	gcom, err := parseURL(gcomRoot, false)
	if err != nil {
		return nil, errors.New("missing or invalid Grafana.com API URL")
	}
	if gcomToken == "" {
		return nil, errors.New("missing Grafana.com API token")
	}
	exchanger, err := authn.NewTokenExchangeClient(exchange, authn.WithHTTPClient(statusClient(client)))
	if err != nil {
		return nil, errors.New("invalid token exchange configuration")
	}
	stackURLs := cache.NewExpiring()
	var exchanges singleflight.Group
	return func(ctx context.Context, namespace string) (Grafana, error) {
		ns, err := types.ParseNamespace(namespace)
		if err != nil || ns.StackID < 1 {
			return nil, ErrPermissionDenied
		}
		cached, ok := stackURLs.Get(ns.StackID)
		var root *url.URL
		if ok {
			root = cached.(*url.URL)
		} else {
			root, err = lookupStack(ctx, client, gcom, gcomToken, ns.StackID)
			if err != nil {
				return nil, atStep("lookup_stack", err)
			}
			stackURLs.Set(ns.StackID, root, stackURLTTL)
		}
		result, err, _ := exchanges.Do(namespace, func() (any, error) {
			ctx, status := observeStatus(ctx)
			access, err := exchanger.Exchange(ctx, authn.TokenExchangeRequest{Namespace: namespace, Audiences: []string{"grafana"}})
			if err == nil && access.Token == "" {
				err = errGrafanaResponse
			}
			return access, withStatus(err, *status)
		})
		if err != nil {
			return nil, atStep("exchange_token", err)
		}
		return newGrafanaClient(root, client, openapi.APIKeyAuth(accessTokenHeader, "header", result.(*authn.TokenExchangeResponse).Token)), nil
	}, nil
}

func lookupStack(ctx context.Context, client *http.Client, root *url.URL, token string, id int64) (*url.URL, error) {
	endpoint := root.JoinPath("instances", strconv.FormatInt(id, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, withStatus(errGrafanaResponse, resp.StatusCode)
	}
	var instance struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&instance); err != nil {
		return nil, withStatus(err, resp.StatusCode)
	}
	stack, err := parseURL(instance.URL, true)
	return stack, withStatus(err, resp.StatusCode)
}
