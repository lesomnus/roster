package cmd

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"

	app "github.com/lesomnus/roster/rstr"
)

type windowStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s windowStream) Context() context.Context { return s.ctx }

// No polling and no session write are needed to cut a stream carrying
// a holder whose known expiry falls before the credential's own end.
func TestAStreamStopsAtTheKnownHolderDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		until := func(row proto.Message, next grpc.StreamHandler) error {
			ctx := frame.Into(t.Context(), &frame.Frame{Row: row})
			return untilHolderExpires(nil, windowStream{ctx: ctx}, nil, next)
		}
		for _, delegated := range []bool{false, true} {
			end := time.Now().Add(time.Minute)
			h := app.Holder_builder{DateExpired: timestamppb.New(end)}.Build()
			var row proto.Message = h
			if delegated {
				row = app.Delegation_builder{Holder: h}.Build()
			}
			err := until(row, func(_ any, ss grpc.ServerStream) error {
				<-ss.Context().Done()
				x.ErrorIs(context.Cause(ss.Context()), auth.ErrExpired)
				x.Equal(end, time.Now())
				return ss.Context().Err()
			})
			x.Equal(codes.Unauthenticated, status.Code(err))
			err = until(row, func(any, grpc.ServerStream) error {
				t.Fatal("a stream opened at the holder deadline")
				return nil
			})
			x.Equal(codes.Unauthenticated, status.Code(err))
		}
	})
}
