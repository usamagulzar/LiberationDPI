package fetch

import (
	"fmt"
	"net/http"
	"net/url"
)

type urlProxy struct{ port int }

func (u *urlProxy) proxy(*http.Request) (*url.URL, error) {
	return url.Parse(fmt.Sprintf("http://127.0.0.1:%d", u.port))
}
