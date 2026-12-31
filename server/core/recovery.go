package core

import (
	"context"

	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
)

// RecoveryAdmin describes a person currently administering a tenant.
// A sign-in path is what the rows permit. Only a recovery drill can tell
// whether the person has their factors and can actually get in.
type RecoveryAdmin struct {
	Alias       string
	Direct      bool // at least one binding to them personally
	Managed     bool // a live identity at the provisioning connection
	SignIn      bool // a route into the user console
	Independent bool // one route works without the provisioning directory
	Scheduled   bool // administration ends without another write
	Eligible    bool // independent and no scheduled end
}

// Recovery is [Administered] with the people and their paths into the user
// console. With a target, the reader may stop at finding they administer
// nothing. A directory typically suspends somebody who holds no such role.
type Recovery func(ctx context.Context, tx dialect.Driver, tenant, target pdid.Id) (map[pdid.Id]RecoveryAdmin, error)

func (s Core) recovery(ctx context.Context, tx dialect.Driver, tenant pdid.Id) (map[pdid.Id]RecoveryAdmin, error) {
	return s.recoveryFor(ctx, tx, tenant, pdid.Nil)
}

func (s Core) recoveryFor(ctx context.Context, tx dialect.Driver, tenant, target pdid.Id) (map[pdid.Id]RecoveryAdmin, error) {
	if s.rules.Recovery == nil {
		return nil, status.Error(codes.FailedPrecondition, "this server cannot check the tenant's recovery administrators")
	}

	return s.rules.Recovery(ctx, tx, tenant, target)
}

// lastAdmin is asked with the person's and then the tenant's lock held.
// Keep the last independent way in, or the last working sign-in where all
// rely on the directory. Even a tenant with no visible sign-in path keeps
// its last administrator. A scheduled end cannot stand in for any of them.
// A designation protects its holder separately, even after eligibility lapses.
func (s Core) lastAdmin(ctx context.Context, tx dialect.Driver, tenant, target pdid.Id) (bool, error) {
	admins, err := s.recoveryFor(ctx, tx, tenant, target)
	if err != nil {
		return false, err
	}
	leaving, ok := admins[target]
	if !ok {
		return false, nil
	}
	for who, other := range admins {
		if who == target || other.Scheduled {
			continue
		}
		if other.Independent || !leaving.SignIn || (!leaving.Independent && other.SignIn) {
			return false, nil
		}
	}

	return true, nil
}

// IndependentIssuer rules out a second name for the directory's issuer.
// Distinct issuers can still share an upstream login. A drill tests that.
func IndependentIssuer(issuer, directory string) bool {
	return spelt(issuer) != "" && spelt(issuer) != spelt(directory)
}
