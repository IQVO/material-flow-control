package errdesc_test

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/errdesc"
)

func TestTextDropsQueryUserinfoAndNumbers(t *testing.T) {
	_, numErr := strconv.Atoi("secret-number")
	bad := []string{"http://user:secret@host:secret"}
	_, parseErr := url.Parse(bad[0])
	cases := []error{
		fmt.Errorf("call upstream: %w", &url.Error{Op: "Get", URL: "http://user:secret@upstream/items?token=secret", Err: errors.New("refused")}),
		fmt.Errorf("read limit: %w", numErr),
		fmt.Errorf("configure: %w", parseErr),
	}
	for _, err := range cases {
		if got := errdesc.Text(err); strings.Contains(got, "secret") {
			t.Errorf("leaked: %q", got)
		}
	}
}
