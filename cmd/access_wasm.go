//go:build js && wasm

package cmd

import (
	"context"
	app "github.com/lesomnus/roster/rstr"
	"google.golang.org/grpc"
)

// SandboxAccess uses the normal access recorder. The sandbox has no periodic
// flush loop, so commit pending records when the operator opens Access.
func (s *Server) SandboxAccess() grpc.UnaryServerInterceptor {
	record := s.accessed().Unary()
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if info.FullMethod == app.AccessService_List_FullMethodName {
			if err := s.Access.Flush(ctx); err != nil {
				return nil, err
			}
		}
		return record(ctx, req, info, next)
	}
}

// SandboxClosed is what this server answers nobody on a port ([Server.closed]),
// for the doors a page's own screens call through: a call refused in a
// deployment is refused in the page.
func (s *Server) SandboxClosed() func(method string) bool { return s.closed() }
