package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/spin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSCIMSweepLogsOnlyTheFailureCategory(t *testing.T) {
	const detail = "private-test-value"
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{errors.New(detail), "storage operation failed"},
		{status.Error(codes.Unavailable, detail), "storage unavailable"},
		{fmt.Errorf("%s: %w", detail, context.DeadlineExceeded), "context deadline exceeded"},
	} {
		var b bytes.Buffer
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&b, nil)))
		run := spin.Tolerate("SCIM approval expiry", func(context.Context) error { return scimSweepError(tc.cause) })
		require.NoError(t, run(ctx))
		require.Contains(t, b.String(), tc.want)
		require.NotContains(t, b.String(), detail)
	}
	require.NoError(t, scimSweepError(nil))
	require.ErrorIs(t, scimSweepError(fmt.Errorf("%s: %w", detail, context.Canceled)), context.Canceled)
}
