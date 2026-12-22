package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
)

// Installing an app from its document (#714), and bringing a tenant up to it.
//
// # Which of four a tenant is
//
// **The app is not in it** -- no holder of the app's name, or one with no
// record and none of the app's roles: the flags' steps, with `NAME-app` made
// of every release's `allow`, `NAME-everything` of every release's `serves`,
// and each role the app ships of what every release gave it. The record is
// written last, as the newest release.
//
// **It records release n**: each role that is there is widened, as
// `RoleService/Widen` widens one -- adding only what nothing in it covers --
// by what the releases after n gave it, and by nothing else. A role is never
// compared with the document's whole, so a method a tenant's administrator
// took out stays out. A role the app ships that a release after n first names
// is made; **one a release up to n named that is not there is said, and not
// made again**: it was there, and somebody took it out. Then the record is
// written. Where n is the newest already, nothing is widened; a record above
// the document's newest -- a later document applied, then an earlier one -- is
// said and nothing is done, and the record is never lowered.
//
// **The app was installed before there was a record** -- its holder and its
// roles are there, with no label: it is recorded as the newest release and
// given nothing, and each role is said with what of the document it does not
// hold. Which release it had is not written anywhere to read, and taking it
// for the first would give back whatever a tenant took out since. `--from n`
// says it had release n, and then it is the second.
//
// # Release 0: an install begun and not finished
//
// A first install records release **0** in the first write it makes -- in the
// holder's `Add` where it makes the holder, and in the write that labels it
// `roster.app` where the holder was there -- and moves it to the newest in its
// last. So 0 is an install that was begun and applied no release: one a
// refusal, a failed write or a cancelled command stopped half way. The next
// run reads it as the second case with n = 0, so every role there is widened
// by what every release gave it and every role the app ships that is not there
// is made, and it ends with the rows a run that was never stopped writes. The
// one difference from a first run: a `NAME-app` that was there before the
// app's holder was is left alone by a first run, and widened by the run that
// finishes a stopped one. Without it, the holder and the roles a stopped run
// had made read as an app installed before there was a record, and were given
// nothing, for good. `--from` beside 0 is refused; the flags' way writes no 0.
//
// In every one but the record above, `NAME-app`, `NAME-everything`,
// `app-administrator`, the bindings and the nomination are made or put back
// where they are gone, as the flags' way does: that is how an operator puts an
// app back after a tenant ended it. `TenantService/Install` by a key does not
// put back what a tenant took away from an app installed there
// ([overTheWire]), and has no `--adopt` or `--from`.
//
// # Worked out, then written
//
// Every read is made and every sentence said before anything is written: the
// writes are a list the reads made ([installStep]), and `--dry-run` says the
// list and writes none of it. So the dry run and the run after it say the
// same sentences, and a dry run is what a run would do and not a second
// account of it. The newest release is the last write, so a run stopped
// before it is finished by the next (release 0, above).

// installStep is one sentence an install says, and the write it stands for;
// either may be empty.
type installStep struct {
	said  string
	write func(context.Context) error
}

// installed is what the writes of one install hand to each other: the rows a
// write made that a later one names.
type installed struct {
	who, appRole, everyRole, administers []byte
	borrower                             pdid.Id
}

// readDocument is what `in` says with a document, refused before anything is
// opened as [AppInstall.read] refuses the flags: the people `Administer`
// names, each once.
func (in AppInstall) readDocument() ([]string, error) {
	d := in.Document
	if in.Tenant == "" {
		return nil, invocation(errors.New("--tenant: which tenant to install it into"))
	}
	if len(in.Allow) > 0 || len(in.Serves) > 0 {
		return nil, invocation(errors.New("--file: the document says what --allow and --serves would, release by release; say one or the other"))
	}
	if in.Name != "" && in.Name != d.Name {
		return nil, invocation(fmt.Errorf("APP %s: the document is %s's; leave APP out, or name it as the document does", in.Name, d.Name))
	}
	if at, why := d.refused(); at != "" {
		return nil, invocation(fmt.Errorf("--file: %s: %s", at, why))
	}
	if in.From < 0 || in.From > d.Newest() {
		return nil, invocation(fmt.Errorf("--from %d: a release of %s's document, 1 to %d", in.From, d.Name, d.Newest()))
	}
	people := aliasesOf(in.Administer)
	if len(people) > 0 && len(d.serves(0)) == 0 {
		return nil, invocation(errors.New("--administer: people hold the app's own methods, which the document's serves names; it names none"))
	}

	return people, nil
}

// installDocument is [InstallApp] for `in.Document`: see the top of this file.
func installDocument(ctx context.Context, s *cmd.Server, in AppInstall) ([]string, error) {
	said, _, err := installAsked(ctx, s, in, nil)

	return said, err
}

// overTheWire is an install asked for by a verb of `TenantService` --
// `Install`, and a template's app in `Provision` ([installDeclared]) -- and
// not by the command: nil is the command, and `embedded`.
//
// Two things differ. A tenant that needs `--adopt` or `--from` is refused:
// each is an operator's judgement about a tenant, and the verb has neither.
// And unless `mends` -- an operator, or the box -- what a tenant took away
// from an app installed there, a release of 1 or more recorded, is not put
// back: a nomination that is gone refuses it, and a binding or a role of the
// app's that is gone is left and said (`server/core/install.go`).
type overTheWire struct {
	mends bool
}

// installAsked is [installDocument] asked by `wire`, answering also the
// release the tenant is recorded at once it is done.
func installAsked(ctx context.Context, s *cmd.Server, in AppInstall, wire *overTheWire) ([]string, int, error) {
	people, err := in.readDocument()
	if err != nil {
		return nil, 0, err
	}
	d := *in.Document
	name, tenant := d.Name, in.Tenant
	allow, serves, newest := d.allow(0), d.serves(0), d.Newest()

	// What InstallApp reads before it writes, read the same way and refused
	// in the same words.
	at := rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build()
	tn, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    at,
		Select: rstr.TenantSelect_builder{}.Build(),
	}.Build())
	if err != nil {
		return nil, 0, fmt.Errorf("--tenant %s: %w", tenant, err)
	}
	at = rstr.TenantRef_builder{Id: tn.GetId()}.Build()

	admins := make([][]byte, 0, len(people))
	for _, alias := range people {
		v, err := holderFound(ctx, s, at, alias)
		if err != nil {
			return nil, 0, err
		}
		if v == nil {
			return nil, 0, fmt.Errorf("--administer %s: nobody of %s is called that", alias, tenant)
		}
		admins = append(admins, v)
	}

	existing, err := roleNamed(ctx, s, at, AppRole(name))
	if err != nil {
		return nil, 0, err
	}
	if existing != nil {
		if err := appRoleIsRosters(ctx, s, existing, tenant, name); err != nil {
			return nil, 0, err
		}
	}
	administers, err := roleNamed(ctx, s, at, core.AppAdministrator)
	if err != nil {
		return nil, 0, err
	}
	if administers != nil && len(serves) > 0 {
		if err := administersAnApp(ctx, s, administers, tenant); err != nil {
			return nil, 0, err
		}
	}
	everything, err := roleNamed(ctx, s, at, EveryRole(name))
	if err != nil {
		return nil, 0, err
	}
	if everything != nil && len(serves) > 0 {
		if err := everyRoleIsTheApps(ctx, s, at, everything, tenant, name); err != nil {
			return nil, 0, err
		}
	}
	who, err := holderFound(ctx, s, at, name)
	if err != nil {
		return nil, 0, err
	}

	// The roles it ships, each there or not: one there of that name that is
	// not the app's is refused, as a `NAME-everything` that is not is --
	// widened, it would hand whoever holds it the app's methods at another
	// app, or name them at roster.
	shipped := map[string][]byte{}
	for _, alias := range d.shipped() {
		id, err := roleNamed(ctx, s, at, alias)
		if err != nil {
			return nil, 0, err
		}
		if id == nil {
			continue
		}
		v, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
			Ref:    rstr.RoleRef_builder{Id: id}.Build(),
			Select: rstr.RoleSelect_builder{App: rstr.HolderSelect_builder{}.Build()}.Build(),
		}.Build())
		if err != nil {
			return nil, 0, err
		}
		if who == nil || !bytes.Equal(v.GetApp().GetId(), who) {
			return nil, 0, fmt.Errorf("%s already has a role %s, and it is not @%s/%s's", tenant, alias, tenant, name)
		}
		shipped[alias] = id
	}

	steps := []installStep{}
	say := func(f string, args ...any) { steps = append(steps, installStep{said: fmt.Sprintf(f, args...)}) }
	write := func(w func(context.Context) error) { steps = append(steps, installStep{write: w}) }
	r := &installed{who: who}

	if who != nil {
		own, err := appsOwn(ctx, s, who, name)
		if err != nil {
			return nil, 0, err
		}
		h, err := holdingOf(ctx, s, who, existing, everything)
		if err != nil {
			return nil, 0, err
		}
		switch {
		case own, h.empty():
		case wire != nil:
			return nil, 0, status.Errorf(codes.FailedPrecondition, "@%s/%s is already there and holds %s: the app's key would be answered with all of it, "+
				"and whoever signs in as it would hold the app's methods. Whether it is the app's is an operator's to say: "+
				"roster app install --tenant %s --file … --adopt", tenant, name, h, tenant)
		case !in.Adopt:
			return nil, 0, fmt.Errorf("@%s/%s is already there and holds %s: the app's key would be answered with all of it, "+
				"and whoever signs in as it would hold the app's methods. Name the app something else, or say --adopt", tenant, name, h)
		default:
			say("adopted @%s/%s, which already held %s; the app is answered with all of it.", tenant, name, h)
		}
	}

	// Which release the tenant has had, and so which of the four it is.
	record, recorded, err := releaseOf(ctx, s, who)
	if err != nil {
		return nil, 0, err
	}
	there := existing != nil || everything != nil || len(shipped) > 0
	const (
		fresh = iota
		since
		unrecorded
	)
	how, n := fresh, 0
	switch {
	case who == nil || (!recorded && !there):
		if in.From != 0 {
			return nil, 0, invocation(fmt.Errorf("--from %d: %s is not in %s yet, and is installed from its first release; --from is for a tenant it was installed in before there was a record", in.From, name, tenant))
		}
	case recorded && record == 0 && in.From != 0:
		return nil, 0, invocation(fmt.Errorf("--from %d: an install of %s in %s was begun and not finished (@%s/%s records release 0); run it again without --from, and it is finished", in.From, name, tenant, tenant, name))
	case recorded:
		if in.From != 0 {
			return nil, 0, invocation(fmt.Errorf("--from %d: @%s/%s records release %d already; --from is for a tenant %s was installed in before there was a record", in.From, tenant, name, record, name))
		}
		how, n = since, record
	case in.From != 0:
		how, n = since, in.From
	case wire != nil:
		// Recorded as the newest and given nothing, the tenant could never
		// be told which release it had: `--from` is refused once there is a
		// record. So the verb, which has no `--from`, does not decide it.
		return nil, 0, status.Errorf(codes.FailedPrecondition, "@%s/%s is in %s, with its roles, and records no release of %s: "+
			"which it had is an operator's to say, roster app install --tenant %s --file … --from n", tenant, name, tenant, name, tenant)
	default:
		how, n = unrecorded, newest
	}

	// What the tenant took away from an app installed there stays away,
	// unless the caller mends ([overTheWire]). Release 0 is an install
	// stopped before its nomination, which never was: finished as the
	// command finishes it.
	kept := wire != nil && !wire.mends && recorded && record >= 1

	if recorded && record > newest {
		// A later document applied, then this one: nothing of it is this
		// document's to give, and the record is never lowered.
		said := []string{fmt.Sprintf("@%s/%s records release %d of %s, and this document's newest is %d: nothing is done.", tenant, name, record, name, newest)}
		if s.Control == nil {
			return said, record, nil
		}
		keys, err := keysSaid(ctx, s, tenant, name, who, d)
		if err != nil {
			return nil, 0, err
		}

		return append(said, keys...), record, nil
	}

	// The holder, made where there is none; and labelled the app's.
	if who == nil {
		write(func(ctx context.Context) error {
			v, _, err := holderNamed(ctx, s, at, name, map[string]string{rstr.LabelApp: name, rstr.LabelAppRelease: "0"})
			r.who = v
			return err
		})
	}
	write(func(ctx context.Context) error {
		labels := map[string]string{rstr.LabelApp: name}
		if how == fresh {
			// Begun: in the same write, so that no run stopped after it
			// leaves a holder that reads as installed before a record.
			labels[rstr.LabelAppRelease] = "0"
		}
		_, err := labelled(ctx, s, rstr.HolderRef_builder{Id: r.who}.Build(), labels)
		return err
	})
	if s.Control != nil {
		write(func(ctx context.Context) error {
			var err error
			r.borrower, err = cmd.HolderNamed(ctx, s.Control, name)
			return err
		})
	}

	// A role of the three kinds, as the case says: made where there is none
	// (or said gone), widened by the releases after n, or said with what it
	// lacks.
	role := func(alias string, id []byte, all, after []string, of func() []byte, made string, gone string, into *[]byte) error {
		if id == nil {
			if gone != "" {
				say("%s", gone)
				return nil
			}
			say("%s", made)
			write(func(ctx context.Context) error {
				v, _, err := roleOnce(ctx, s, at, alias, all, of())
				if into != nil {
					*into = v
				}
				return err
			})
			return nil
		}
		if into != nil {
			*into = id
		}

		switch how {
		case fresh:
			say("%s already has role %s; left as the tenant has it.", tenant, alias)
		case since:
			have, err := methodsOf(ctx, s, id)
			if err != nil {
				return err
			}
			added := uncovered(have, after)
			if len(added) == 0 {
				say("%s already has role %s; left as the tenant has it.", tenant, alias)
				return nil
			}
			say("%s's role %s is widened by %d method(s) of %s's releases after %d: %s.", tenant, alias, len(added), name, n, strings.Join(added, ", "))
			write(func(ctx context.Context) error {
				_, err := s.Ungated.Role().Widen(ctx, rstr.RoleWidenRequest_builder{
					Ref:     rstr.RoleRef_builder{Id: id}.Build(),
					Methods: after,
				}.Build())
				return err
			})
		case unrecorded:
			have, err := methodsOf(ctx, s, id)
			if err != nil {
				return err
			}
			if lacks := uncovered(have, all); len(lacks) > 0 {
				say("%s's role %s lacks %d method(s) of %s's document, and is given none: %s.", tenant, alias, len(lacks), name, strings.Join(lacks, ", "))
			} else {
				say("%s's role %s holds all %s's document gives it.", tenant, alias, name)
			}
		}

		return nil
	}

	// Of an app installed there, a role of the app's that is gone stays gone
	// where the tenant's taking away is kept ([overTheWire]), and so do the
	// bindings to it; a binding that is gone from a role that is there, too.
	//
	// Of the served half -- `NAME-everything`, `app-administrator`, the app's
	// bindings to them -- only where a release the tenant has had served
	// something: before that they were never there to be taken out, and the
	// first release that serves makes them, whoever asks.
	servedKept := kept && d.servedBy(n)
	tookOut := func(alias string, kept bool) string {
		if !kept {
			return ""
		}
		return fmt.Sprintf("%s has no role %s, which @%s/%s held: the tenant took it out, and it is left so; an operator's install puts it back.", tenant, alias, tenant, name)
	}
	bind := func(kept bool, role []byte, alias string, to []byte, of []byte, w func(ctx context.Context) error) (bool, error) {
		if kept && role != nil {
			there, err := boundTo(ctx, s, role, to, of)
			if err != nil {
				return false, err
			}
			if !there {
				say("@%s/%s holds role %s no more: the tenant took it out, and it is left so; an operator's install puts it back.", tenant, name, alias)
				return false, nil
			}
		}
		write(w)
		return true, nil
	}

	if err := role(AppRole(name), existing, allow, d.allow(n), func() []byte { return nil },
		fmt.Sprintf("@%s/%s may call %d method(s) in %s through role %s.", tenant, name, len(allow), tenant, AppRole(name)), tookOut(AppRole(name), kept), &r.appRole); err != nil {
		return nil, 0, err
	}
	if existing != nil || !kept {
		if _, err := bind(kept, existing, AppRole(name), who, nil, func(ctx context.Context) error { return ensureBinding(ctx, s, r.appRole, r.who, nil) }); err != nil {
			return nil, 0, err
		}
	}

	if len(serves) > 0 {
		if err := role(EveryRole(name), everything, serves, d.serves(n), func() []byte { return r.who },
			fmt.Sprintf("@%s/%s holds %d method(s) of its own at itself through role %s.", tenant, name, len(serves), EveryRole(name)), tookOut(EveryRole(name), servedKept), &r.everyRole); err != nil {
			return nil, 0, err
		}
		if everything != nil || !servedKept {
			if _, err := bind(servedKept, everything, EveryRole(name), who, nil, func(ctx context.Context) error { return ensureBinding(ctx, s, r.everyRole, r.who, nil) }); err != nil {
				return nil, 0, err
			}
			for i, v := range admins {
				write(func(ctx context.Context) error { return ensureBinding(ctx, s, r.everyRole, v, nil) })
				say("@%s/%s may hand on %s's methods at @%s/%s through role %s.", tenant, people[i], name, tenant, name, EveryRole(name))
			}
		}

		// roster's verbs for the app, as the flags' way: never widened, since
		// it names them all. The one that is there is used, and one is made
		// only where there is none: an `Add` refused as `AlreadyExists` ends
		// the transaction it is in, which `TenantService/Install` and a
		// template's second app are written in.
		r.administers = administers
		switch {
		case administers == nil && servedKept:
			say("%s", tookOut(core.AppAdministrator, servedKept))
		case administers == nil:
			say("%s has role %s, naming the %d method(s) of roster's that reach an app's rows.", tenant, core.AppAdministrator, len(core.ForAnApp))
			write(func(ctx context.Context) error {
				var err error
				r.administers, _, err = roleOnce(ctx, s, at, core.AppAdministrator, core.ForAnApp, nil)
				return err
			})
		default:
			say("%s already has role %s; left as the tenant has it.", tenant, core.AppAdministrator)
		}
		if administers != nil || !servedKept {
			written, err := bind(servedKept, administers, core.AppAdministrator, who, who, func(ctx context.Context) error { return ensureBindingFor(ctx, s, r.administers, r.who, r.who) })
			if err != nil {
				return nil, 0, err
			}
			if written {
				say("@%s/%s reads and writes what is its own at roster through role %s, for itself.", tenant, name, core.AppAdministrator)
			}
			for i, v := range admins {
				write(func(ctx context.Context) error { return ensureBindingFor(ctx, s, r.administers, v, r.who) })
				say("@%s/%s administers @%s/%s at roster through role %s, for @%s/%s.", tenant, people[i], tenant, name, core.AppAdministrator, tenant, name)
			}
		}
	}

	for _, alias := range d.shipped() {
		all := d.role(0, alias)
		gone := ""
		if shipped[alias] == nil {
			switch first := d.firstNamed(alias); {
			case how == since && first <= n:
				gone = fmt.Sprintf("%s has no role %s, which release %d of %s shipped: somebody took it out, and it is not made again.", tenant, alias, first, name)
			case how == unrecorded:
				gone = fmt.Sprintf("%s has no role %s, which %s's document ships: it is not made, since @%s/%s was installed before a release was recorded.", tenant, alias, name, tenant, name)
			}
		}
		if err := role(alias, shipped[alias], all, d.role(n, alias), func() []byte { return r.who },
			fmt.Sprintf("@%s/%s ships role %s in %s, naming %d method(s) of its own.", tenant, name, alias, tenant, len(all)), gone, nil); err != nil {
			return nil, 0, err
		}
	}

	if s.Control != nil {
		// The nomination, as the flags' way: looked for by the control
		// plane's holder, which a dry run looks up and does not make.
		var nominated *rstr.Nomination
		switch borrower, err := cmd.ControlHolder(ctx, s.Control, name); {
		case status.Code(err) == codes.NotFound:
		case err != nil:
			return nil, 0, err
		default:
			nominated, err = nominationOf(ctx, s, at, borrower)
			if status.Code(err) != codes.NotFound && err != nil {
				return nil, 0, err
			}
		}
		switch {
		case nominated == nil && kept:
			// The tenant ended it (`roster app uninstall` is an operator
			// ending it for them): an app at its own start does not put
			// itself back.
			return nil, 0, status.Errorf(codes.FailedPrecondition,
				"@%s/%s records release %d of %s and nothing nominates %s's key in %s: this tenant ended it. "+
					"An operator puts it back: roster app install --tenant %s --file …",
				tenant, name, record, name, name, tenant, tenant)
		case nominated == nil:
			say("%s's key is answered as @%s/%s in %s.", name, tenant, name, tenant)
			write(func(ctx context.Context) error {
				_, err := s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
					Tenant:     at,
					BorrowerId: r.borrower.Bytes(),
					ActsAs:     rstr.HolderRef_builder{Id: r.who}.Build(),
					Name:       name,
				}.Build())
				return err
			})
		case !bytes.Equal(nominated.GetActsAs().GetId(), who):
			say("%s's key is nominated as somebody else in %s; left as the tenant has it.", name, tenant)
		}
	}

	// The record, written last: a run stopped before it records 0, which the
	// next finishes.
	switch {
	case how == since && n == 0:
		say("an install of %s in %s was begun and not finished: it is finished now, and @%s/%s has had release %d of %s.", name, tenant, tenant, name, newest, name)
	case how == unrecorded:
		say("@%s/%s was installed before a release was recorded: it is recorded at release %d of %s, and given nothing.", tenant, name, newest, name)
	case how == since && n == newest:
		say("@%s/%s has had release %d of %s, the newest: nothing is widened.", tenant, name, n, name)
	case how == since:
		say("@%s/%s has had release %d of %s, and had had %d.", tenant, name, newest, name, n)
	default:
		say("@%s/%s has had release %d of %s.", tenant, name, newest, name)
	}
	if !recorded || record != newest {
		write(func(ctx context.Context) error {
			_, err := labelled(ctx, s, rstr.HolderRef_builder{Id: r.who}.Build(), map[string]string{rstr.LabelAppRelease: strconv.Itoa(newest)})
			return err
		})
	}

	if s.Control == nil {
		say("this deployment has no control plane, so nothing nominates %s in %s and no key is answered as @%s/%s.", name, tenant, tenant, name)
	} else {
		keys, err := keysSaid(ctx, s, tenant, name, who, d)
		if err != nil {
			return nil, 0, err
		}
		for _, v := range keys {
			say("%s", v)
		}
	}

	said := []string{}
	for _, v := range steps {
		if v.said != "" {
			said = append(said, v.said)
		}
		if v.write != nil && !in.DryRun {
			if err := v.write(ctx); err != nil {
				return nil, 0, err
			}
		}
	}

	return said, newest, nil
}

// releaseOf is the release the holder `who` records ([rstr.LabelAppRelease]),
// and whether it records one; nil records none.
func releaseOf(ctx context.Context, s *cmd.Server, who []byte) (int, bool, error) {
	if who == nil {
		return 0, false, nil
	}
	got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: who}.Build(),
		Select: rstr.HolderSelect_builder{Labels: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return 0, false, err
	}
	v, ok := got.GetLabels()[rstr.LabelAppRelease]
	if !ok {
		return 0, false, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, false, fmt.Errorf("the app's holder records release %q, which is no release; it is written by this command alone", v)
	}

	return n, true, nil
}

// boundTo is whether `role` is bound to `who` as an install binds it: across
// the tenant where `of` is nil ([ensureBinding]), and for the app `of`
// otherwise ([ensureBindingFor]).
func boundTo(ctx context.Context, s *cmd.Server, role, who, of []byte) (bool, error) {
	vs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
		Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{
			Role:   rstr.RoleRef_builder{Id: role}.Build(),
			Holder: rstr.HolderRef_builder{Id: who}.Build(),
		}.Build()},
	}.Build())
	if err != nil {
		return false, err
	}
	for _, v := range vs.GetItems() {
		if of == nil && len(v.GetSite().GetId()) == 0 {
			return true, nil
		}
		if of != nil && bytes.Equal(v.GetApp().GetId(), of) {
			return true, nil
		}
	}

	return false, nil
}

// methodsOf is what the role `id` names.
func methodsOf(ctx context.Context, s *cmd.Server, id []byte) ([]string, error) {
	v, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref:    rstr.RoleRef_builder{Id: id}.Build(),
		Select: rstr.RoleSelect_builder{Methods: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	return v.GetMethods(), nil
}

// uncovered is each of `want` that nothing of `have` covers: what a widen by
// `want` adds ([core.Widened]), and what a role lacks of it.
func uncovered(have, want []string) []string {
	return core.Widened(have, want)[len(have):]
}

// keysSaid is a sentence for each key of the app's that is presented to
// roster -- on its holder in the tenant with no `app`, and on its holder at
// the control plane -- that is not revoked and has not expired: the methods
// of every release's `allow` and `itself` it does not cover
// ([AppDocument.Calls]), and the line that mints one that does. A narrowed
// deployment key lists nothing and is answered as the app's holder in the
// tenant, and so falls short of nothing.
//
// **A key does not follow a role** (the owner's word on #714): a key is a
// list, written once, and what it reaches does not move after it was minted.
// So an install changes no key, and says which fall short.
//
// By identifier, as the flags' way names them: a key's alias is personal.
//
// With no key of either kind it ends on two sentences, one for each kind
// (#792): the narrowed deployment key, for an app the deployment runs, and a
// key of the tenant's own listing every method the document calls, for an app
// handed one, installed in one tenant where the control plane is somebody
// else's. A document that calls nothing at roster ends on the first
// alone: a key that allows nothing is refused, so there is no command to give.
func keysSaid(ctx context.Context, s *cmd.Server, tenant, name string, who []byte, d AppDocument) ([]string, error) {
	calls := d.Calls()
	all := strings.Join(calls, ",")
	out := []string{}
	now := time.Now()

	live := func(plane *cmd.Server, holder []byte) ([]*rstr.ApiKey, error) {
		got := []*rstr.ApiKey{}
		after := ""
		for {
			vs, err := plane.Ungated.ApiKey().List(ctx, rstr.ApiKeyListRequest_builder{
				Filters: []*rstr.ApiKeyFilter{rstr.ApiKeyFilter_builder{Holder: rstr.HolderRef_builder{Id: holder}.Build()}.Build()},
				Select: rstr.ApiKeySelect_builder{
					Methods: z.Ptr(true), DateExpired: z.Ptr(true), DateRevoked: z.Ptr(true), App: rstr.HolderSelect_builder{}.Build(),
				}.Build(),
				Size:  100,
				After: after,
			}.Build())
			if err != nil {
				return nil, err
			}
			for _, k := range vs.GetItems() {
				switch {
				case len(k.GetApp().GetId()) > 0:
				case k.HasDateRevoked():
				case k.HasDateExpired() && !k.GetDateExpired().AsTime().After(now):
				default:
					got = append(got, k)
				}
			}
			if after = vs.GetNext(); after == "" {
				return got, nil
			}
		}
	}
	short := func(k *rstr.ApiKey) []string {
		out := []string{}
		for _, m := range calls {
			if !coveredBy(k.GetMethods(), m) {
				out = append(out, m)
			}
		}
		return out
	}

	deployment := []*rstr.ApiKey{}
	if v, err := cmd.ControlHolder(ctx, s.Control, name); err == nil {
		if deployment, err = live(s.Control, v.Bytes()); err != nil {
			return nil, err
		}
	} else if status.Code(err) != codes.NotFound {
		return nil, err
	}
	for _, k := range deployment {
		id, err := pdid.From(k.GetId())
		if err != nil {
			return nil, err
		}
		if len(k.GetMethods()) == 0 {
			out = append(out, fmt.Sprintf("key %s on %s is narrowed: it lists nothing, is answered as @%s/%s in %s, and falls short of nothing.", id, name, tenant, name, tenant))
			continue
		}
		if lacks := short(k); len(lacks) > 0 {
			out = append(out, fmt.Sprintf("key %s on %s does not cover %d method(s) %s's document calls: %s; one that does: roster control key add --allow '%s' %s.",
				id, name, len(lacks), name, strings.Join(lacks, ", "), all, name))
		} else {
			out = append(out, fmt.Sprintf("key %s on %s covers every method %s's document calls.", id, name, name))
		}
	}

	tenants := []*rstr.ApiKey{}
	if who != nil {
		var err error
		if tenants, err = live(s, who); err != nil {
			return nil, err
		}
	}
	for _, k := range tenants {
		id, err := pdid.From(k.GetId())
		if err != nil {
			return nil, err
		}
		if lacks := short(k); len(lacks) > 0 {
			out = append(out, fmt.Sprintf("key %s on @%s/%s does not cover %d method(s) %s's document calls: %s; one that does: roster key add --tenant %s --holder %s --allow '%s'.",
				id, tenant, name, len(lacks), name, strings.Join(lacks, ", "), tenant, name, all))
		} else {
			out = append(out, fmt.Sprintf("key %s on @%s/%s covers every method %s's document calls.", id, tenant, name, name))
		}
	}

	if len(deployment) == 0 && len(tenants) == 0 {
		out = append(out, fmt.Sprintf("%s has no key yet: roster control key add --narrowed %s.", name, name))
		if len(calls) > 0 {
			out = append(out, fmt.Sprintf("a key of %s's own that covers every method %s's document calls: roster key add --tenant %s --holder %s --allow '%s'.", tenant, name, tenant, name, all))
		}
	}

	return out, nil
}

// coveredBy is whether something of `have` covers the method `m`.
func coveredBy(have []string, m string) bool {
	for _, h := range have {
		if frame.Covers(h, m) {
			return true
		}
	}

	return false
}
