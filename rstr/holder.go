package rstr

// Hand-written, beside the generated, for the reason `tenant.go` gives: what a
// holder's labels say about it is read by the server and by the consumers on
// the far side of the wire, and each must read it the same way.

// LabelDeclared is the label a row a file or a front door's own configuration
// declared carries, and its value is what declared it: `config: login`, a
// file's name. Written by what applies that file, in process, and by no
// caller (`cmd.Undeclared`).
const LabelDeclared = "roster.declared"

// LabelApp is the label `roster app install` writes on the holder it makes for
// an app in a tenant, or takes with `--adopt`, and its value is the name the
// app was installed under. Written by that command, at the box, and by no
// caller (`cmd.Undeclared`). Nothing reads it to decide what anybody may do.
const LabelApp = "roster.app"

// LabelAppRelease is the label `roster app install --file` writes beside
// [LabelApp], on the same holder: the number of the last release of the app's
// document applied in that tenant, `1` and on; `0` is an install that was
// begun and applied no release, which a first install writes in its first
// write and moves to the newest in its last, so that the next run finishes
// one that was stopped half way. A later install widens the
// roles the app ships by what the releases after it added, and by nothing
// else, so that what a tenant took out of one is not put back
// (`docs/apps.md`). Written by that command, at the box, and by no caller
// (`cmd.Undeclared`); never lowered, and left by `roster app uninstall`.
// Nothing reads it to decide what anybody may do.
const LabelAppRelease = "roster.app.release"

// NoPerson is whether a holder's own row says it is a machine: a front door's
// ([LabelDeclared]) or an app's ([LabelApp]).
//
// A tenant's holders are not all people, and a directory built on roster lists
// people. The LDAP directory, the SCIM endpoint and `roster scim adopt` leave
// such a holder out by this, and so may a directory of an app's own
// (`docs/apps.md`). It is one test for the two labels, so that the readers do
// not each keep a copy that one of them forgets to widen.
//
// It reads `labels` alone, so a holder read without them is no machine to it.
// What it cannot see -- a holder nothing labelled, like the one `roster scim
// provision` makes -- each reader leaves out by what it knows of its own.
func (x *Holder) NoPerson() bool {
	l := x.GetLabels()

	return l[LabelDeclared] != "" || l[LabelApp] != ""
}

// NoWayIn is whether an answer of `HolderService.SignsIn` is of somebody with
// no way in yet: no account at a provider, no credential, no key. A badge is
// not one, since it opens a station and signs nobody in.
//
// One test, read on both sides of the wire: by `arrives`, which matches
// somebody to the address an operator entered only until they have arrived,
// and by roster, which mints an invitation for somebody only until then
// (`HolderService.Invite`) and lets one be spent only until then
// (`Link.invite`). Two copies of it would be two answers to who has arrived.
func (x *HolderSignsInResponse) NoWayIn() bool {
	return len(x.GetIdentities()) == 0 && len(x.GetCredentials()) == 0 && len(x.GetKeys()) == 0
}
