package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func observeChatAbort(next http.Handler, address string) (http.Handler, error) {
	observer, err := url.Parse(address)
	if err != nil || observer.Scheme != "http" || observer.Hostname() != "127.0.0.1" || observer.Port() == "" || observer.User != nil {
		return nil, errors.New("chat abort observer must be an explicit loopback HTTP endpoint")
	}
	client := &http.Client{
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/v1/chat/completions") {
			next.ServeHTTP(w, r)
			return
		}
		ingress := r.Context()
		forward, cancel := context.WithCancelCause(context.WithoutCancel(ingress))
		stop := context.AfterFunc(ingress, func() {
			defer cancel(context.Cause(ingress))
			response, err := client.Post(observer.String(), "", nil)
			if err == nil {
				_ = response.Body.Close()
			}
		})
		defer func() {
			if stop() {
				cancel(nil)
			}
		}()
		next.ServeHTTP(w, r.WithContext(forward))
	}), nil
}
