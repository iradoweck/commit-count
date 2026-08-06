package net

import (
	"fmt"
	"io"
	"net/http"
)

type Requester func(req *http.Request) ([]byte, error)

type Wrapper func(Requester) Requester

// HTTPError carries the HTTP status code from a non-2xx response so that
// callers can decide whether the failure is worth retrying (e.g. a 401/403
// auth error never is, while a 5xx might be transient).
type HTTPError struct {
	StatusCode int
	Body       []byte
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %d: %s", e.StatusCode, string(e.Body))
}

func Compose(wrappers ...Wrapper) Wrapper {
	return func(r Requester) Requester {
		for _, wrapper := range wrappers {
			r = wrapper(r)
		}
		return r
	}
}

func TokenAuth(token string) Wrapper {
	return func(r Requester) Requester {
		return func(req *http.Request) ([]byte, error) {
			req.Header.Add("Authorization", fmt.Sprintf("bearer %s", token))
			return r(req)
		}
	}
}

func MakeRequester(client *http.Client) Requester {
	return func(req *http.Request) ([]byte, error) {
		resp, err := client.Do(req)
		if err != nil {
			return []byte{}, err
		}
		defer resp.Body.Close()

		bodyText, err := io.ReadAll(resp.Body)
		if err != nil {
			return []byte{}, err
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return bodyText, &HTTPError{StatusCode: resp.StatusCode, Body: bodyText}
		}

		return bodyText, nil
	}
}
