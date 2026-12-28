package cli

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/doorpg"
	"github.com/lesomnus/roster/server/pd"
)

// A local command with access to the site's session database. It needs
// neither the issuer nor a running Door, so an operator can end sessions
// even while sign-in is unavailable.
func newCmdDoorRevoke(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "revoke",
		Brief: "revoke one holder's PostgreSQL sessions on one site and print the number removed",
		Flags: flg.Flags{
			&flg.String{Name: "site", Brief: "the site ID in door.browser.sites"},
			&flg.String{Name: "subject", Brief: "the holder UUID as the site sees it"},
		},
		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			site, _ := flg.Find[string](cl, "site")
			if site == "" || strings.TrimSpace(site) != site {
				return invocation(errors.New("--site: give one configured site ID"))
			}
			sub, _ := flg.Find[string](cl, "subject")
			id, err := pdid.Parse(sub)
			if err != nil || id.Domain() != pd.HolderDomain || id.String() != sub {
				return invocation(errors.New("--subject: give a canonical holder UUID"))
			}

			b := c.Door.Browser
			var found *cmd.DoorSite
			for i := range b.Sites {
				if b.Sites[i].ID == site {
					if found != nil {
						return errors.New("door.browser.sites: --site matches more than one site")
					}
					found = &b.Sites[i]
				}
			}
			if found == nil {
				return errors.New("door.browser.sites: no site matches --site")
			}
			if found.Session.Store != "postgres" {
				return errors.New("--site: only PostgreSQL sessions can be revoked immediately")
			}
			dsn, err := b.Postgres.Value()
			if err != nil || dsn == "" {
				return errors.New("door.browser.postgres: a readable session DSN is required")
			}

			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			db, err := doorpg.Open(ctx, dsn)
			if err != nil {
				return err
			}
			defer db.Close()
			n, err := db.Site(site).RevokeSubject(ctx, sub)
			if err != nil {
				return errors.New("door: session revocation could not be confirmed")
			}
			cl.Printf("%d\n", n)
			return next(ctx)
		}),
	}
}
