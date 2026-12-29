package scim_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

// A directory snapshot write that keeps losing its version is retried
// three times and reported as a conflict without a scimType.
func TestTheScimEndpointAnswersAVersionThatMovedAsItDid(t *testing.T) {
	x := require.New(t)

	var tries atomic.Int32
	moving := grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if info.FullMethod == rstr.ProfileProviderService_WriteDirectory_FullMethodName {
			tries.Add(1)
			return nil, status.Error(codes.Aborted, "the observation changed")
		}

		return next(ctx, req)
	})
	d := stand(t, moving)

	id := d.someone(t, "versioned", erinOid)
	code, got, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id, map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{{"op": "replace", "path": "displayName", "value": "Renamed"}},
	})
	x.Equal(http.StatusConflict, code, "%v", got)
	x.Nil(got["scimType"], "%v", got)
	x.EqualValues(4, tries.Load(), "a version that moved is asked again three times, and then answered")
	x.Equal("versioned", d.directory(t, id).GetDisplayName())
}
