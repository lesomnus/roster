package relay

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// Emails is `roster.EmailService` for the person signed in: their addresses
// (`List`). Every other method is `Unimplemented`.
func (r *Relay) Emails() rstr.EmailServiceServer { return &emails{r: r} }

type emails struct {
	rstr.UnimplementedEmailServiceServer

	r *Relay
}

// List is the person's addresses that somebody checked, as `standing`'s
// `Accounts.Addresses` answers them: the one proved first first, which is the
// address a token's `email` says. One nobody checked is not among them.
//
// Each item holds its `address` and nothing else. They are answered whole: no
// cursor is answered, and the request's size, cursor, order and select are not
// read. A filter may name the person and nothing more; one that asks for a
// single row is refused `InvalidArgument`.
//
// Nothing is kept: each call is the reads `Addresses` makes, one for the list
// and one for each address, and its errors are the answer as they are. One
// address that is not the person's is such an error: `Addresses` compares whose
// each is, and nothing is answered but `Unavailable`, with why in the app's log.
func (s *emails) List(ctx context.Context, req *rstr.EmailListRequest) (*rstr.EmailListResponse, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range req.GetFilters() {
		if err := themselves(holder, f.GetHolder(), "holder: these are the addresses of whoever is signed in"); err != nil {
			return nil, err
		}
		if f.HasRef() {
			return nil, status.Error(codes.InvalidArgument, "ref: the addresses of whoever is signed in are answered whole; name none")
		}
	}

	addresses, err := s.r.accounts.Addresses(ctx, holder)
	if err != nil {
		if errors.Is(err, standing.ErrUnreachable) {
			// The caller is told no more than that, and `standing` leaves saying
			// why to whoever asked it.
			log.From(ctx).WarnContext(ctx, "roster could not be asked for the addresses of the person signed in", slog.Any("error", err))
		}

		return nil, err
	}
	items := make([]*rstr.Email, 0, len(addresses))
	for _, v := range addresses {
		items = append(items, rstr.Email_builder{Address: v}.Build())
	}

	return rstr.EmailListResponse_builder{Items: items}.Build(), nil
}
