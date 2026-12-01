# What roster decides about a call

What this page is: **every rule a call is held to, one line each** -- where it
is written, and the test that holds it. [permissions.md](permissions.md) tells
the same thing as a story, with examples; this is the list to check a
deployment, a page or a change against.

Five kinds of thing are on it, and what tells them apart is what can change
them:

| | what it is | what changes it |
| --- | --- | --- |
| **Rules that hold whoever is asking** | written into `server/core` and the listeners | nothing a tenant or a deployment configures |
| **Where a grant reaches** | five places a role is held in, and what each reaches | which role is bound where; never how far a place reaches |
| **What roster does by itself** | rows it writes that nobody asked for by name: who administers a new tenant, who manages a new group | nothing; they are undone by the ordinary writes |
| **What a tenant or a deployment switches** | a setting, or the list of one of roster's own roles | whoever may write it |
| **What roster leaves** | things it could have had a rule about and does not | a deployment, by refusing in a hook it names ([operating.md](../operating.md) § *A hook a deployment refuses a write by*) |

The last section reads the list back: which of the first kind are roster's
opinion more than anybody's safety, and so might be a deployment's to say.

`TestTheRulesPageNamesRealTests` reads this file, and fails for a test named
here that is not there.

## In what order a call is decided

1. **Who is calling**, by the credential -- and the credential's own list of
   methods, which only ever narrows what its holder may do.
2. **The gate**: a role of theirs names the method. A few methods ask for no
   role: they take no *whose* (`MeService`), or are their tenant's
   `self-service` role, which reaches nobody else.
3. **The wall**: which rows the call reads and writes. Another tenant's are
   never among them, and inside a tenant it is where the caller holds *the
   method this call is*.
4. **The rules**, about this request and this row.

A row somebody may not see is not said to be there, so a call that the wall
refuses is answered as one about a row nobody has. What each step's refusal is
answered with, and every other failure, is the next section.

## What a failure is answered with

**A caller reads the code, and not the words.** The words say what was wrong
to whoever reads them, and change from one release to the next; the code is
what a page or a client branches on. The HTTP status is what the transcoder
(`server.http.addr`, and the HTTP half of every other port) answers for the code, in the error's
JSON (`{"code":"not_found","message":"…"}`), but where the row says otherwise.
What the transcoder refuses before any server is asked is that JSON too.

**`Unavailable` and `Internal` are never roster refusing a call.** Each is
roster itself failing, and is not mended by changing the request.

| the failure | the code | HTTP | what a caller does |
| --- | --- | --- | --- |
| nobody by that reference | `NotFound`, *Holder not found* and the like, for every read and every verb that names a row but an erase, which is the last row. A `List` filtered to it answers nothing, and no error | 404 | stop asking about that reference |
| somebody of another tenant | `NotFound`, in the words nobody is answered in: another tenant's row is not said to be there | 404 | as for nobody |
| somebody erased | `NotFound`, as for nobody | 404 | as for nobody; a person erased is brought back at the box alone (`roster restore`) |
| somebody out of the caller's reach in a site | `NotFound`, as for nobody. A verb about the whole tenant (the tenant's own, and every write of `Connection`, `GroupExposure`, `Host`, `HostProof`, `MailDomain`, `Nomination`, `Site`, `SiteMembership`) is `PermissionDenied`, *is about the whole tenant, and you hold it only in part of it*, whether or not the row is there; and so is `GroupService/Update`, *you hold nothing for that group*, of a group that is there and of one that is not | 404 / 403 | ask somebody who holds the method across the tenant |
| no credential | `Unauthenticated`, *who is asking?*, on every method of every port but the three `AuthService` answers a stranger (`SignIn`, `Offers`, `Which`) | 401 | sign in, or send the key |
| a credential that is none: a key nobody minted, one expired or revoked, one of somebody stopped, a scheme nobody reads | `Unauthenticated`, in two sentences that do not tell these apart. A stream already open is ended with it too, when whoever opened it may not any more | 401 | throw the credential away and sign in again |
| a method the caller lacks | `PermissionDenied`, *no role of yours allows that*, or of a key that does not list it, *this credential is not for that*. A method of the tenant's `self-service` role asked about somebody else's row is `NotFound`, as the wall answers it | 403 / 404 | ask whoever writes the roles, or use a key that lists the method |
| a row that exists already | `AlreadyExists`, *Site already exists* and the like, for an alias, an address, a name taken in the tenant, and a second account at one provider for one person (`IdentityService/Add`, *this person already has a … identity*) | 409 | it is there: read it |
| a request that cannot be taken as it is written | `InvalidArgument`: a field left out or empty, too long, or of the wrong form; a reference with no key in it; a version left out where the verb needs one; a moment or a mark the server stamps | 400 | mend the request; sent again as it is, it is refused again |
| one rule's refusal | `FailedPrecondition` where what is refused is the state the write would leave: the tenant's last administrator, somebody's last way in, a site with something still in it, a row a file declares. `PermissionDenied` where it is how far the caller reaches: a grant wider than they hold, a password not their own (`Set` writes one's own, `Issue` somebody else's), what their organisation says of them on their own profile (`profile.department`, `profile.employee_no`, `profile.title`) | 400 / 403 | the words say what would be right; sent again as it is, it is refused again |
| a version that moved, or a race roster lost to another write | `Aborted`. A version that moved is *date_updated: it has changed since the version you sent; read it again and send the write again*, from every verb that takes one; the version is `date_updated`, as the read answered it. A race roster lost is *… ask again*: a role's methods changed each time `Widen` or `Narrow` read them, or a tenant's `group-manager` role was being made by another call | 409 | read the row again and send the write again with its `date_updated`; a write that sent none, ask again |
| a general write | `Unimplemented`, *is not served; it is how the servers write, not how a caller asks*: every `Patch`, the three `Apply`s there are (`Connection`, `Role`, `Tenant`), `CredentialService`'s reads, the `Add` of `ApiKey`, `Badge`, `Consent`, `Credential` and `Delegation`, and `Consent`'s `Erase`. It is decided after the gate, so a caller who lacks the method is `PermissionDenied` first | 501 / 403 | use the entity's own verb (`Update`, `Widen`, `Realias`, …), where it has one |
| a method nobody serves | `Unimplemented`, gRPC's own *unknown method* or *unknown service*, before anybody is asked who they are. Over HTTP it is a 404, and so is a path that names no method at all | 404 | the server is older than the client, or the name is wrong |
| a body that cannot be read as the request | `InvalidArgument`, *the body is not JSON of …*: one that is not JSON, or JSON that is not the request; *the body is not a protobuf of …*: an `application/proto` body that does not parse. Over HTTP, where the transcoder reads the body | 400 | mend the request |
| a body of a type the call does not take | `InvalidArgument`, *… does not take a body of "text/plain"*. Over HTTP | 415 | send it as `application/json` or `application/proto` |
| a body larger than the server takes | `ResourceExhausted`, *the request is larger than this server takes*, four megabytes unsaid. Not the rate limit's: it is refused however long the caller waits | 413 | send less |
| an HTTP method a call does not take | `Unimplemented`, *… does not take PUT; it takes POST*. Over HTTP | 405 | send it as a `POST` |
| the deployment is not set up for it | `Unimplemented`, from every verb, where what is missing is what the deployment was set up with -- a key, a resolver, a listener, a setting, an owner -- and not a row's state: *this deployment holds no key to wrap a seed with*, *nobody leaves by a link here*, *this deployment cannot check whether a name is yours*, *this deployment has no owner*, and others | 501 | do not offer it; whoever runs the deployment turns it on |
| too many calls | `ResourceExhausted`, *too many calls; wait and ask again*, with a `RetryInfo` that says how long. A stream cut for falling behind is the same code | 429 | wait as long as `RetryInfo` says, then ask again; open a stream again |
| a deadline | `DeadlineExceeded`. A call that named no deadline is given `server.timeout`, thirty seconds unsaid; a stream is given none | 504 | ask again; a write may have been made, so read first |
| a deployment's hook refusing | `PermissionDenied`, *refused by this deployment's hook: "…"*, in the hook's words, quoted and cut to eighty bytes. Nothing was written | 403 | the deployment's rule; ask whoever runs it |
| a deployment's hook not answering | `Unavailable`, *this deployment's hook did not answer, and nothing was written*: past `hook.timeout` or the caller's deadline, nobody listening, or an answer that is an error | 503 | ask again later; nothing was written |
| roster itself failing | `Unavailable` where what roster stores in could not be reached or would take no more, `Internal` for anything else that failed, a panic among them. An error that carried no status says nothing of what failed, which is on roster's log at `ERROR`; a status a server made on purpose passes as it was made, its sentence with it, as a write refused for somebody forgotten while it was being written is (operating.md § *Destroying somebody*). Neither is a refusal of the call | 503 / 500 | ask again later; tell whoever runs the deployment, with the time |
| an `Erase` of a row another row still names | `FailedPrecondition`, *… is still named by another row and cannot be erased*: the store refused to delete it, and which row names it is not said. No `Erase` a caller is served deletes a row -- each marks its row erased -- so it is met only where something deletes one, and where a rule asks first: a `Connection` a `MailDomain` of its tenant routes to, which is named | 400 | erase or move what names it first |
| an `Erase` of a row that is not there | `OK`, erasing nothing and answering that nothing was erased, in every service whose erase is served: `ApiKey`, `Badge`, `Binding`, `Connection`, `Credential`, `Delegation`, `Email`, `Group`, `GroupExposure`, `GroupMembership`, `Holder`, `Host`, `HostProof`, `Identity`, `MailDomain`, `Nomination`, `Phone`, `Relation`, `Role`, `Site`, `SiteMembership`, `Team`, `TeamMembership`. The same of a row of another tenant, of one erased already and of one out of the caller's reach in a site, so that nothing is told by it; a caller who lacks the method is `PermissionDenied` first, and so is somebody who holds a verb about the whole tenant only in part of it, and a row that is there is held to every rule its erase asks | 200 | take it as *it is gone*; asked again after a timeout, it is answered the same |

`TestTheManualsTableOfFailuresIsWhatIsAnswered` sends each failure a test can
make to a verb of five or six services, over gRPC and through the transcoder,
and holds the code and the status to this table's, reading the rows from this
page. `TestAVersionThatMovedIsAbortedInOneSentence` asks each of the seventeen
verbs that take a version with one that has moved, and holds each to the same
code, status and sentence. `TestADeploymentNotSetUpForSomethingIsUnimplemented`
asks the verbs that answered a deployment not set up `FailedPrecondition`.
`TestAnEraseOfNothingIsDone` asks the erase of every service the row names
about a row that is not there, in each of the four ways.

## Where a grant reaches

A role is a list of methods. Holding one somewhere is a **grant**, and it
reaches where it was made -- for each method on its own, whatever else its
holder holds elsewhere.

| held | by | reaches | held to it by |
| --- | --- | --- | --- |
| **across the tenant** | a binding with no site, to somebody or to a group they are in; a grant a file makes ([file-policy.md](file-policy.md)) | every row of the tenant | `TestARoleIsWhatOpensIt` · `TestAGroupCarriesItToo` |
| **in a site** | a binding made in that site | what is the site's -- its roles, bindings, teams, groups, and each one's memberships -- and **the people who are of it** (`SiteMembership`), with what is theirs | `TestABindingInASiteNarrowsTheSecondAxis` · `TestAGrantMadeInASiteReachesThePeopleOfThatSite` · `TestAPlaceInATeamIsReadWhereTheTeamIs` · `TestAStationBoundInASiteChecksTheBadgesOfThatSitesPeople` |
| **in a team** | a role held in it (`TeamMembership.role`) | the team's site, as a binding there does; and of the team's members, **that team's** alone. A team of no site reaches the tenant | `TestATeamAdministratorManagesTheirOwnTeam` · `TestARoleIsPerTeamAndThereforePerSite` |
| **in a group, managing it** | a manager's role held in it (`GroupMembership.role`), which names only what changes a group | that group: who is in it, what it is called, erasing it | `TestAGroupsManagersDecideItsMembers` · `TestARoleHeldInAGroupReachesNoFurther` · `TestAManagerOfAGroupReachesWhoTheyPutInIt` |
| **nowhere** | the tenant's `self-service` role, which everybody of it holds and nobody is bound | **the caller's own** rows, and nobody else's | `TestWhatSomebodyDoesToTheirOwnAccountNeedsNoRole` · `TestWhatIsSomebodysOwnReachesNobodyElse` |

And of all five:

| | held to it by |
| --- | --- |
| a call is narrowed to where its caller holds the method it is: a role held across the tenant does not carry one held in a site anywhere else | `TestAGrantReachesWhereItWasMadeWhateverElseIsHeld` |
| somebody's own rows are theirs to read and write wherever they are, or nowhere | `TestAPlaceInATeamIsReadWhereTheTeamIs` · `TestWhatIsSomebodysOwnReachesNobodyElse` |
| somebody of no site is reached by whoever holds the method across the tenant, and by themselves | `TestAGrantReachesWhereItWasMadeWhateverElseIsHeld` |
| a row a read or a list is asked to bring along (`select`) is read by its own rule, and one out of reach comes back as its reference alone | `TestASelectReadsAnEdgeByItsOwnRule` · `TestAListTakesASelect` |
| being on a team with no role, or in a group nothing is bound to, gives nothing; being of a site gives the person nothing, and puts them within a grant made there | `TestAMembershipWithNoRoleIsStillAMembership` |
| no grant reaches another tenant | `TestARoleDoesNotCrossTheWall` · `TestTheTenantWallStillApplies` |
| where somebody reaches is said once a site, in the order the sites were made, to them (`MeService/Get`) and of them (`HolderService/Reaches`) | `TestWhereSomebodyReachesIsSaidOnceAndInOrder` |
| an app that holds the sync stream in a site is told that what somebody it may read may call changed, wherever in the tenant the grant was written, and is told nothing of anybody it may not read (`SYNC_REASON_REACH`) | `TestAFollowerInASiteIsToldOfAGrantMadeAcrossTheTenant` |

There is no sixth place. What wants something finer -- *the people of this
group, and of that one not* -- is what roster leaves.

### What a grant made in part of the tenant never writes

These are the tenant's as a whole. A method held in a site, in a team or in a
group does not write one, whatever it names (`server/core/tenantwide.go`).

| | held to it by |
| --- | --- |
| the tenant itself: `TenantService`'s `Close`, `Restore`, `Update` | `TestAVerbAboutTheWholeTenantIsHeldAcrossIt` |
| `Connection`, `Host`, `HostProof`, `MailDomain`, `Nomination`, `Site`: every write of each | `TestWhatIsTheTenantsAsAWholeIsWrittenAcrossIt` |
| a person made, and a person erased who is not the caller; who is of which site | `TestAGrantMadeInASiteReachesThePeopleOfThatSite` |
| a team or a group of no site, made | `TestAPlaceInATeamIsReadWhereTheTeamIs` |
| and a team of no site is named once in its tenant, as a team of a site is in its site, under two callers at once too | `TestATeamOfNoSiteIsNamedOnceInItsTenant` |
| which relying party's tokens carry a group (`GroupExposure`) | `TestWhoAGroupIsShownToIsTheTenantsToSay` |
| the trail, read | `TestTheTrailIsTheTenantsAsAWhole` |

## The rules that hold whoever is asking

### Nobody is given more than they were given

| | written in | held to it by |
| --- | --- | --- |
| No binding, no call about anybody else | `cmd/policy.go` | `TestSomebodyWithNoBindingMayCallNothing` |
| A pattern in a role matches whole segments and nothing smaller | `cmd/policy.go` | `TestARoleMayNameAServiceOrAPackage` |
| A credential narrows and never widens: a key calls what its list names **of** what its holder holds, a delegation likewise, and an empty list is not everything | `cmd/auth.go` | `TestAKeyReachesWhatItWasMadeFor` · `TestAKeyReachesNothingElse` · `TestAnEmptyGrantColumnIsNotAWholeGrant` · `TestATokenNarrowedToNothingStaysThatWay` |
| A key or a delegation that would open no door is not minted: a key with no name, or allowing nothing; a delegation for nobody, bound to nobody, allowing nothing, or already ended. Each is `InvalidArgument` | `server/core/apikey.go`, `server/keys/delegate.go` | `TestAKeyThatAllowsNothingIsRefusedRatherThanMinted` · `TestNothingMintsADelegationThatOpensNoDoor` |
| A delegation is the person it is about and is worth nothing without the key it was given to | `server/keys/delegate.go` | `TestADelegationIsThePersonAndNotTheApp` · `TestADelegationAloneIsWorthNothing` · `TestADelegationIsBoundToWhoeverWasGivenIt` |
| An app is handed a delegation for the methods it may itself call -- by its credential's list **and** by what whoever it is has been bound -- and for no other | `server/vouch/delegate.go` | `TestADelegationIsWithinWhatItsCallerMayCall` |
| A request says who is asking one way: a header that is there and names nobody is refused, two keys are neither, and a header answers before a cookie does | `server/keys/acting.go` | `TestActingForNobodyIsNotCallingAsOneself` · `TestWhatSaysWhenSomebodySignedInIsWhatTheCallCameWith` |
| A key of the deployment's, narrowed to a tenant, is whoever that tenant nominated for it, and nobody until a request names the tenant | `cmd/auth.go` | `TestADeploymentKeyIsNarrowedToWhoATenantNominatedForIt` · `TestANarrowedKeyDoesNothingUntilARequestNamesATenant` · `TestAKeyNobodyNominatedBorrowsNothing` |
| A key of the deployment's is not the deployment: it calls its list, and is held to every rule here | `server/core/declared.go` | `TestAKeyOfTheDeploymentsIsNotTheDeployment` |
| What somebody is told they hold is what the gate enforces | `cmd/policy.go` | `TestMeSaysWhatTheGateSays` · `TestMeAnswersWhatTheCredentialLeavesOfWhatIsHeld` |
| What an organisation says of somebody -- `department`, `employee_no`, `title` -- is not theirs to change: their own `Update` that differs from what is stored in one is refused, `PermissionDenied`, naming it, and one carrying all three as stored is written; whoever holds `HolderService/Update` by a binding, a team or a group, a directory's provisioner and the box write them, their own among them; an app acting through a delegation is the person, and is refused | `server/core/own.go` | `TestSomebodyChangingTheirOwnProfileKeepsWhatTheirOrganisationSaysOfThem` · `TestSomebodySignedInKeepsWhatTheirOrganisationSaysOfThem` |
| A grant is at one app, the one its role names (`Role.app`): a role of an app's gives nothing at roster -- no method, no site, nothing `MeService/Get` says -- and nothing at another app, whatever its methods are called | `cmd/policy.go` | `TestARoleOfAnAppGivesNothingAtRoster` · `TestAMethodBothAppsServeIsHeldAtTheOneTheRoleNames` |
| `HolderService/Reaches` is asked at an app: with neither `app` nor `roster` the caller is answered about itself, of its own roles; about another app only whoever holds `BindingService/List` across the tenant or for that app is, about roster only across the tenant, and anybody else is refused saying which was asked | `server/core/holder.go` | `TestReachesIsAskedAtAnApp` · `TestAnAppsAdministratorHoldsRostersVerbsForThatAppAlone` |
| A group says whose it is (`Group.app`): a role of an app's is bound to a person or to a group of that app, and bound to the tenant's own group or to another app's is refused naming both; a group of an app's takes that app's roles and no other; nor is a role of an app's a manager's role in a group, which is roster's | `server/core/agree.go`, `server/core/group.go` | `TestARoleOfAnAppIsBoundToAPersonOrToAGroupOfThatApp` · `TestAGroupSaysWhoseItIs` · `TestAnAppsRoleIsNoManagersRole` |
| Taking somebody out of an app is ending their place in its group, or their binding: at the next `Reaches` the app is answered nothing of what the group gave | `cmd/policy.go` | `TestSomebodyTakenOutOfAnAppsGroupHoldsNothingOfIt` |
| A role of an app's takes no alias roster finds a role of its own by: `self-service`, `group-manager`, `everything`, `app-administrator`, `login-app`, `account`, `scim` | `server/core/agree.go` | `TestAnAppsRoleTakesNoNameRosterKeeps` |
| roster's verbs held for one app (`Binding.app`) reach that app's roles, the bindings of them, its groups and their memberships, and the keys that are for it: a list answers that app's rows, a read of another row is `NotFound`, and a write of one is refused naming the app; `Reaches` is answered at that app and refused at roster and at every other; at the gate the grant counts for those verbs and no other, whatever its role names after | `server/core/forapp.go`, `cmd/apps.go`, `cmd/policy.go` | `TestAnAppsAdministratorHoldsRostersVerbsForThatAppAlone` |
| A place on a team carries a role of roster's and no other: one of an app's is refused, put on the team with it or patched to it, naming the app, and reaches nobody | `server/core/agree.go`, `cmd/policy.go` | `TestAnAppsRoleIsNotHeldInATeam` |
| Somebody who holds one of roster's verbs for an app and in a site holds two grants: a list answers the rows of that site and the rows of that app, each once, a write is let through where either reaches the row, and neither reaches a row past itself by the other | `cmd/policy.go`, `cmd/apps.go`, `server/core/forapp.go` | `TestAGrantInASiteAndOneForAnAppReachWhatEitherReaches` |
| What somebody is told they hold says which apps a verb held for one app is for (`apps`), and `everywhere` holds none of it: it is what is held across the whole tenant | `cmd/policy.go`, `server/me/me.go` | `TestWhatIsHeldForAnAppIsSaidApart` |
| A binding for an app is of a role of roster's naming nothing but the verbs that reach an app's rows; it says no site, and a binding of an app's own role says no app; one for an app and one for another are two grants | `server/core/forapp.go` | `TestARoleForAnAppNamesOnlyWhatReachesAnAppsRows` |
| A role of roster's held for an app administers nothing of the tenant, whatever it names | `cmd/policy.go`, `server/core/administered.go` | `TestARoleHeldForAnAppAdministersNothing` |
| What ends an app's holder ends the roles and the groups that are of it, and the bindings and the keys that are for it, whoever's: erasing the holder erases them in the same act, a restore brings the holder back and none of them, and no road that destroys a holder's row leaves a role behind to be read as roster's: the database refuses to delete the row of a holder that a role, a group, a binding or a key still names as its app, and what destroys somebody blanks their row and deletes none | `server/core/takeaway.go` | `TestWhatEndsAnAppsHolderEndsItsRoles` · `TestWhatEndsAnAppsHolderEndsItsGroups` · `TestWhatEndsAnAppsHolderEndsTheBindingsForIt` · `TestWhatEndsAnAppsHolderEndsTheKeysForIt` · `TestNoRoadThatDestroysAHolderLeavesARoleOfRosters` · `TestAnAppsRowsKeepTheHolderItIsFrom` · `TestAForgetFinishesForAPersonAndForAnAppsHolder` |
| A list of roles, groups, bindings or keys filtered by an app answers the rows whose `app` is that holder, of what the caller may see, and widens nothing: an app's administrator filtering by another app is answered nothing | `proto/app/role.proto`, `group.proto`, `apikey.proto` | `TestAnAppsRowsAreListedByTheApp` · `TestTheBoxListsAnAppsRolesByTheApp` |
| `roster app install --serves` writes a role of the app's naming what it serves, bound to the app's holder and to the people `--administer` names, who then hold it at the app and hand it on there; the tenant's administrators' role is not written to; a second run writes nothing and puts back what is gone, and goes on for the app's own holder -- the one that carries `roster.app` with the app's name -- whatever it holds, its own key among it, while a holder of that name carrying another app's or none is refused as before; a name that is nobody of the tenant is refused with nothing written, and so is a role of that name already there that is roster's or another app's | `cli/app.go` | `TestAnAppIsInstalledWithItsOwnRoleAndWhoAdministersIt` · `TestInstallingBindsNoEveryRoleThatIsNotTheApps` · `TestASecondInstallGoesOnForTheAppsOwnHolderWhateverItHolds` |
| And binds `app-administrator` for the app, beside it, to the app's holder and to the same people, making the role the first time it is needed: they administer the app at roster with nothing else bound to them, and the app reads its own as itself; a `NAME-app` already there that is not roster's, or an `app-administrator` naming more than reaches an app's rows, is refused with nothing written | `cli/app.go` | `TestInstallingAnAppMakesItsAdministrators` · `TestInstallingBindsNoAppRoleThatIsNotRosters` |
| A role of roster's names what roster serves: one naming no method a port of this deployment registers is refused where it is written, at `Add` and `Widen`, at a port and at the box; a role of an app's is taken as written | `server/core/widen.go`, `cmd/serve.go` | `TestARoleOfRostersNamesWhatRosterServes` · `TestWhatRosterServesIsWhatItsPortsRegister` |
| A key is for one app (`ApiKey.app`), and none is roster's own: a key for an app is no credential at roster, in `authorization` or beside `roster-as`, refused as a key roster does not have is and opening nothing whatever its methods are called; a key of the control plane's is for no app; what somebody is told of their keys says each one's app, by identifier and by alias; `roster key add --app` and `roster me issue-key --app` mint one and say so, and `roster me get` and `roster key list` say a key's app | `server/keys/keys.go`, `server/keys/acting.go`, `server/core/apikey.go`, `cli/key.go`, `cli/me.go` | `TestAKeyForAnAppIsNoCredentialAtRoster` · `TestAKeyOfTheControlPlanesIsForNoApp` · `TestWhatSomebodyIsToldOfTheirKeysSaysWhichAppEachIsFor` · `TestTheBoxMintsAKeyForAnApp` · `TestAPersonMintsTheirOwnKeyForAnAppAndIsToldWhichAppEachIsFor` |
| `TokenService/Introspect` answers a key for an app to that app alone, and a key of roster's to no app: anybody else -- another app, the tenant's administrator -- is answered what a token that is none is, and a key ended is none at the next ask | `server/keys/service.go` | `TestAKeyIsAnsweredToTheAppItIsFor` |
| A key for an app may carry the app's own word about it, its scope (`ApiKey.scope`), given when it is minted on every road and never written after; `Introspect` answers it to that app alone, as it was given; it is at most 256 bytes and refused on a key of roster's, where no app is there to read it; and roster narrows nothing by it, so a key is exactly as wide as its methods say | `server/core/apikey.go`, `server/core/form.go`, `server/keys/service.go`, `account/device.go` | `TestAKeyForAnAppCarriesTheAppsScope` · `TestAScopeIsOnlyAnAppsAndHasALength` · `TestNoWriteChangesAKeysScope` · `TestATerminalsKeyCarriesTheAppsScopeAndItsEnd` |
| A key for an app is that app's row: whoever holds `ApiKeyService`'s `Get`, `List` and `Erase` for it -- the app itself, and its administrators -- lists the keys for it of one person and of everybody, reads one and ends one whoever's it is; a key of roster's or for another app is not seen by it and not ended, refused naming the app; their own are theirs as ever; `Issue` is not among them | `server/core/apikey.go`, `cmd/apps.go`, `server/core/forapp.go` | `TestAnAppReadsAndEndsTheKeysThatAreForIt` |
| A yes that roster refuses at a terminal's sign-in -- a key or a delegation it would not make -- finishes the code: no second yes is taken, and the next poll answers `refused` with the sentence the approval page showed, as `error_description`, and nothing more; a person's own no is `access_denied`, with none; a yes that failed for want of the front door or of roster leaves the code waiting; `roster sign-in` prints the sentence and exits `1`; what a poll answers is the table in `docs/usage/ways-in.md` | `account/device.go`, `cli/signin.go` | `TestATerminalIsToldWhenRosterWouldNotMakeItsKey` · `TestTheCommandSaysWhenRosterWouldNotMakeItsKey` · `TestACodeThatLapsedIsOverWhateverItWasAnswered` · `TestTheTerminalsBeginningIsWhatTheManualSays` |
| A terminal's sign-in names the app (`app`, its alias in the tenant): the person approving is shown it, and the key minted is for it, held to what they hold there or refused as today; `roster sign-in --app` sends it; the request's fields and refusals are the table in `docs/usage/ways-in.md` | `account/device.go`, `cli/signin.go` | `TestATerminalIsSignedInForAnApp` · `TestTheCommandSignsATerminalInForAnApp` · `TestTheTerminalsBeginningIsWhatTheManualSays` |
| Somebody hands an app a delegation of their own (`DelegationService/Issue`), answered once: the app presents its own key and the token in `roster-as` and is answered as the person, within its methods, held to what they hold, and the trail names them, the app and the delegation; another app presenting it, and the token alone, are refused; `Introspect` answers it to that app alone | `server/core/delegation.go`, `server/keys/acting.go` | `TestSomebodyHandsAnAppADelegationOfTheirOwn` |
| What it names is what the person may call at roster at all, and a method they may call nowhere is refused, naming it; it ends no later than `delegation.life` from now, a day unless said, none is that bound and a later end is refused saying it; the app is a live holder of the person's tenant, not the person, and not the app a call through a delegation came through; for anybody else's it is the rule about a way in | `server/core/delegation.go` | `TestADelegationHandedToAnAppIsHeldToItsRules` |
| It ends at its end; when the app ends it with the token (`Revoke`, the app's); when the person ends it by reference (`Erase`); when they sign out everywhere, are suspended or are erased: the next call through it is refused each time | `server/keys/delegate.go`, `cmd/auth.go` | `TestWhatEndsADelegationHandedToAnApp` |
| A call made through a delegation names both on the trail: the person as the actor, the holder that presented it as the caller (`caller_id`, `caller_tenant_id`; a deployment key as itself by its row), and the delegation as `presence`, `roster-as:<id>`; with no delegation the three are empty. The caller is recorded and not asked: what each may call is what it was | `cmd/auth.go`, `server/keys/acting.go`, `cmd/apps.go` | `TestACallThroughADelegationNamesBothOnTheTrail` · `TestSomebodyHandsAnAppADelegationOfTheirOwn` |
| An app asks to act for somebody at a terminal's sign-in (`delegate`): `app` is then required, refused at once without one; the person approving is told it is that app acting as them, and for how long; their yes mints a delegation issued to it, as them, ending that long after, and the poll answers the token once; a front door told a longer life than roster's is refused at the yes and mints nothing; `account.terminal` opens both, and off, both are told so at once | `account/device.go` | `TestAnAppAsksToActForSomebodyAndTheyApproveIt` · `TestTheTerminalsBeginningIsWhatTheManualSays` |

### Nobody hands out what they do not hold

Each is asked at the scope the thing is handed out at, and one of the giver's
grants has to cover the method **on its own** (`server/core/escalate.go`,
`mayGrant`).

| | held to it by |
| --- | --- |
| A binding: the role's methods, where the binding is made | `TestNobodyGrantsWhatTheyDoNotHold` · `TestNobodyGrantsEverythingWhoDoesNotHoldIt` · `TestNobodyGrantsAPatternWiderThanAnythingTheyHold` |
| A role written or widened: its whole list, where it may be bound | `TestNobodyWidensARoleBeyondWhatTheyHold` · `TestAGeneralWriteIsNotAWayRoundTheEscalationRule` · `TestATransactionIsNoWayRoundTheEscalationRule` |
| What is held in a site is handed out in that site, and not across the tenant | `TestASiteAdministratorStaysInTheirSite` · `TestAGroupBoundInOneSiteIsNotAGroupBoundAcrossTheTenant` |
| A role held in a team: its methods, at the team's site | `TestAttachingARoleIsGrantingIt` · `TestNobodyAttachesARoleByPatchingAMembership` · `TestATeamRoleIsNotYoursToHandOut` |
| Putting somebody into a group: everything bound to the group | `TestJoiningAGroupIsGrantingYourselfWhatItHolds` · `TestAGroupBoundToARoleStillAsksWhoeverJoinsSomebody` · `TestWhatYouHoldYouMayPutSomebodyInto` |
| A manager's role names only what changes a group, and a manager does not appoint another | `TestARoleHeldInAGroupReachesNoFurther` · `TestAGroupsManagersDecideItsMembers` |
| A key's methods | `TestNobodyMintsAKeyForWhatTheyDoNotHold` · `TestNobodyMintsAKeyWiderThanThemselves` · `TestNobodyMintsThemselvesAKeyWiderThanTheyAre` |
| And at the key's app: what is held at Foo is minted into a key for Foo, and not into one for another app or one of roster's | `TestAKeyForAnAppIsMintedByWhoeverHoldsItsMethodsThere` |
| An app's key answered as somebody: that person holds no more than whoever nominates them, and a deployment key as itself nominates nobody | `TestNobodyNominatesAHolderWiderThanThemselves` · `TestADeploymentKeyAsItselfWritesNoNomination` |
| What is held through a group is held, and may be passed on | `TestAGroupHeldPermissionIsYoursToPassOn` |
| At the app the role names: what is held at roster hands out nothing at an app, what is held at one app nothing at another or at roster, and the refusal names the app | `TestWhoHoldsEverythingAtOneAppHandsOutThereAndNowhereElse` · `TestAllOfRosterHandsOutNothingAtAnApp` |
| And for what it is held for: what is held across the tenant is handed out across it or for any app, and what is held for one app for that app alone, so an app's administrator makes a second and nobody anything at another app; taking away is the mirror | `TestAnAppsAdministratorMakesASecondAndNoWider` |
| The role everybody holds names only what is somebody's own to do | `TestTheRoleEverybodyHoldsNamesOnlyWhatIsTheirOwn` |

### Nobody takes away what they could not have given

`server/core/takeaway.go`, `server/core/narrow.go`.

| | held to it by |
| --- | --- |
| A binding erased, a role erased or narrowed, a group erased, somebody taken out of a group or a team: what the row gave, at the scope it gave it | `TestNobodyTakesAwayWhatTheyCouldNotHaveGiven` · `TestNobodyTakesAwayWhatARowGaveThem` |
| A narrowing takes out what is named and adds nothing | `TestANarrowTakesOutWhatIsNamedAndAddsNothing` |
| A team erased is every role held in it, taken | `TestATeamIsErasedByWhoeverCouldHaveGivenWhatItGives` |
| A group's manager holds what the group is bound to by being in it, and so may erase it | `TestWhoeverManagesAGroupMayEraseIt` |
| What a row gave is read from the row: a role of the whole tenant, which somebody who erases in one site does not see, is still what its binding gave there, and what a place on a team or a manager's place in a group carried | `TestWhatARowGaveIsReadFromTheRowAndNotAsItsTakerSeesIt` |
| A row that gives nothing any more -- its role erased, or the team or the group it is of -- is taken away by whoever may erase where it is, and a site is emptied of one like any other | `TestWhatGrantsNothingAnyMoreIsTakenAway` · `TestAnOperatorTakesAwayWhatGrantsNothingToo` |
| A grant is made once: one role to one person or one group in one place is one row, under two callers at once too and at the operators' port, so that one taken away is taken away | `TestAGrantIsMadeOnce` · `TestAnOperatorMakesAGrantOnceToo` |

### Nobody writes a way into an account wider than their own, or takes one away

A way in is whatever signs somebody in or acts as them. It is written, and
taken away, by somebody who holds everything the person holds -- and by the
person (`server/core/escalate.go`, `mayReach`).

| | held to it by |
| --- | --- |
| A password issued, a lockout cleared, a second factor enrolled | `TestNobodyWritesTheCredentialOfSomebodyWiderThanThey` · `TestUnlockIsHeldToTheRuleResetIs` · `TestNobodyEnrolsASecondFactorOnSomebodyWiderThanThey` |
| A password is **set** by its own person alone, who says the current one, and that ends every sign-in the old one opened; anybody else's is issued, and shown once | `TestAPersonChangesTheirOwnPassword` · `TestChangingOnesOwnPasswordEndsWhatTheOldOneOpened` |
| A second factor of one's own is taken off only from a sign-in a few minutes old, by the credential the call came with; somebody else's is the rule above | `TestTakingOnesOwnSecondFactorOffTakesAFreshSignIn` |
| And *when* is what that credential says: not a delegation beside a session, not a second key, and not a sign-in that was since ended | `TestWhatSaysWhenSomebodySignedInIsWhatTheCallCameWith` · `TestASignInFromBeforeEverythingWasEndedIsNotFresh` |
| A badge enrolled, unlocked or taken away: a way in at every station as whoever it is for | `TestNobodyEnrolsABadgeForSomebodyWhoHoldsMoreThanThey` |
| A badge is no way into roster: a password beside one signs in and is offered no badge as a factor, and somebody's last way in is not a badge | `TestABadgeIsNoWayToSignIn` |
| Nothing of a badge is somebody's own to do: no verb of `BadgeService` is held through `self-service` | `TestNothingOfABadgeIsSomebodysOwnToDo` |
| An account at a provider, an address, a number | `TestNobodyWritesAWayInForSomebodyWiderThanThey` · `TestSomebodyAddsAWayIntoTheirOwnAccount` · `TestANumberIsSomebodysAsAnAddressIs` |
| A subject moved to another claim | `TestAMoveIsAWayInAndIsHeldToIt` |
| A front door's link of somebody's first sign-in is such a write: somebody it matched who holds more than it is not linked, and is told that an administrator links them rather than answered a failure | `TestSomebodyTheDoorMayNotLinkIsToldWhoCan` · `TestSomebodyTheAccountAppMayNotLinkIsToldWhoCan` |
| Nor is somebody it matched who already signs in through that provider by another account: a second account at one provider is refused, and they are told so, and that an administrator says which is theirs | `TestAnAddressOfSomebodyWithAnotherAccountThereIsARefusal` · `TestAnAddressOfSomebodyWithAnotherAccountThereIsARefusalHereToo` |
| A key on somebody's account | `TestNobodyMintsAKeyOnSomebodyElsesAccount` · `TestNobodyMintsAKeyOnSomebodyElsesHolder` |
| An address claimed onto an account | `TestNobodyClaimsAnAddressOntoAnAccountWiderThanTheirOwn` |
| Any of them erased | `TestAWayInIsTakenAwayByWhoeverCouldWriteIt` · `TestARevokeReachesNobodyWider` · `TestSomebodyRemovesTheirOwnWayInAndNobodyElseS` |
| What somebody holds, for this rule, is everything that reaches them: through a team and through a group too | `TestARoleHeldThroughATeamIsStillHeld` · `TestAPermissionHeldThroughAGroupIsStillHeld` |
| What the **writer** holds is counted where they hold it: a role in a site or on a team is not one to reach the tenant's administrator by | `TestARoleOnATeamIsNotOneToBecomeSomebodyBy` |
| And at roster alone: a role of an app's makes nobody wider or narrower, so whoever may write a way into an account may act as that person at an app; what is roster's counts wherever it is held | `TestAWayInIsAskedOfRostersRolesAlone` |
| And a verb held for one app is roster's: an app's administrator is wider than a helpdesk that holds no such verb, and no wider than whoever holds it across the tenant | `TestAnAppsAdministratorIsWiderThanAHelpdesk` |
| Somebody's keys, and where they are signed in, are read by them, and by whoever holds `HolderService/SignsIn` across the tenant | `TestAKeyIsReadByWhoseItIsAndByWhoeverIsToldTo` · `TestSomebodySeesWhereTheyAreSignedInAndEndsOne` |
| And a key for an app by whoever holds the read for that app, and ended by whoever holds `Erase` for it, whoever's it is | `TestAnAppReadsAndEndsTheKeysThatAreForIt` |
| And `SignsIn` answers all of them -- every account, credential and key somebody has, and not a list's first page -- in the order each was made, which is the order the person reads their own in | `TestHowSomebodySignsInIsAllOfIt` |
| And beside them, in a field of its own and not among the credentials, somebody's badge: that there is one, when its PIN was set and whether it is locked, and never what it says | `TestSignsInSaysABadgeBesideTheRest` |

### Nobody is locked out by a write

| | written in | held to it by |
| --- | --- | --- |
| A tenant is made with somebody who administers it, whole or not at all: a refusal or a failure part way leaves nothing, and the alias free -- at the data plane, at `admin.addr`, at the box, and for a tenant a file declares | `server/core/tenant.go`, `cmd/admin.go` | `TestATenantIsMadeWithSomebodyWhoCanAdministerIt` · `TestATenantMadeAtTheOperatorsPortIsWholeOrNotThere` · `TestAFilesTenantIsWholeOrNotThere` |
| No write leaves a tenant with nobody administering it -- narrowing, erasing, unbinding, suspending, whichever way | `server/core/administered.go` | `TestATenantKeepsSomebodyAdministeringIt` · `TestEveryWriteThatEndsTheLastAdministrationIsRefused` · `TestAnAdministratorThroughAGroupCounts` · `TestTwoNarrowingsCannotBothTakeTheLast` |
| And administering it is holding `/roster.*/*` at roster: a role of an app's naming it administers nothing | `cmd/policy.go` | `TestTheRulesThatProtectATenantReadRostersRoles` |
| Leaving is signed out everywhere and erased, both or neither: the last administrator who asks to leave is refused, and stays signed in | `server/me/me.go` | `TestTheLastAdministratorWhoAsksToLeaveStaysSignedIn` |
| Nor the deployment with nobody operating it, by a key | `server/core/administered.go` | `TestAKeyOfTheDeploymentsIsNotTheDeployment` |
| Nobody removes their last way in, and what is left is one that works: an account at a provider the tenant has a connection to, or a password where the tenant takes one | `server/core/identity.go` | `TestNobodyRemovesTheirLastWayIn` · `TestTheLastWayInSurvivesTwoCallersAtOnce` · `TestALastWayInIsOneThatWorks` |
| A tenant is not closed where nobody could undo it | `server/core/close.go` | `TestClosingIsRefusedWhereNobodyCouldUndoIt` |

A command at the box and an operator at `admin.addr` are not held to the
second: that is who puts it right. Nor is a directory suspending somebody it
removed (`TestADirectoryMaySuspendTheLastAdministrator`).

### A name is somebody's by proof

| | written in | held to it by |
| --- | --- | --- |
| An address nobody proved names nobody, and keeps nobody out -- one left on the row of somebody erased no more than another: it is claimed like any other, and whoever arrives verified at it is a stranger who takes it | `server/core/email.go` | `TestAnAddressNobodyProvedNamesNobody` · `TestNobodyCanHoldAnAddressFromItsOwner` · `TestAnAddressSomebodyErasedNeverProvedIsClaimedLikeAnyOther` · `TestAnAddressSomebodyErasedNeverProvedKeepsNobodyFromArriving` · `TestAnAddressSomebodyErasedNeverProvedKeepsNobodyFromArrivingHereEither` |
| A proved address does not change hands | `server/core/email.go` | `TestAProvedAddressDoesNotChangeHands` |
| Nobody says their own address was checked | `server/core/email.go` | `TestNobodyAssertsThatTheirOwnAddressWasChecked` |
| An address is vouched for by an identity of its own person | `server/core/email.go` | `TestAnAddressIsVouchedForByItsOwnPersonsIdentity` |
| A sign-in through a directory after the first sends roster no attestation that would write nothing -- the address already that person's, and no check the row lacks -- so somebody who holds more than the front door signs in with no refusal at roster for an address that is theirs; a first sign-in, a check newly said and a changed address are attested as ever, and the last, for somebody who holds more, refused | `arrives/arrives.go` | `TestASecondSignInOfSomebodyWhoHoldsMoreSendsNoAttestation` · `TestASignInStillAttestsWhatIsNew` · `TestTheFrontDoorSkipsAnAttestationOnlyWhereRosterWouldWriteNothing` · `TestASignInWhoseAddressCannotBeReadAttestsAsItDid` |
| An account at a provider that somebody connects to their own account is written on a front door's word: `IdentityService/Attest`, which everybody holds over their own row and is taken only through a delegation whose app holds it across the person's own tenant. A key of their own or a session is refused, and so is an app that does not hold it there; `IdentityService/Add` is not theirs to call | `server/core/identity.go` | `TestAnAccountAtAProviderIsAttestedThroughAFrontDoor` · `TestAnAppVouchesOnlyInThePersonsOwnTenant` |
| What a token says of somebody is one answer: the address they proved first, which proving another does not change; what they are called now; and each of their teams' names once | `server/me/me.go`, `login/claims.go` | `TestTheAddressATokenSaysIsTheOneProvedFirst` · `TestMeSaysAddressesInTheOrderTheyWereProved` · `TestATokenNamesSomebodyAsTheyAreCalledNow` · `TestATeamOfOneNameAtTwoSitesIsSaidOnce` |
| An address proved keeps the moment it was first proved: a link confirmed again, or a directory vouching for it again, moves nothing, so proving the first address a second time does not make another the one a token says. Erased and written again, it is proved anew | `server/core/email.go` | `TestAnAddressProvedAgainIsStillTheOneProvedFirst` |
| A link that proves is spent by whoever minted it, and asking roster for one is a front door's and nobody's own | `server/core/email.go` | `TestWhatSomebodyDoesToTheirOwnAccountNeedsNoRole` |
| A subject is the identifier its provider keeps fixed, and a person has one account at a provider -- when two are added at once too | `server/core/identity.go` | `TestASubjectThatLooksLikeAnAddressIsRefused` · `TestASecondAccountAtOneProviderIsRefused` · `TestAPersonHasOneAccountAtAProviderWhenTwoAreAddedAtOnce` · `TestTwoPeopleCannotBeOneSubject` |
| No link is minted to prove an address for somebody who may not sign in -- suspended, erased, or of a closed tenant -- as none is spent for them | `server/core/email.go` | `TestNoLinkProvesAnAddressForSomebodyWhoMayNotSignIn` |
| A provider is named as a connection is, and a subject has no space before or after it; neither is folded into what was meant | `server/core/identity.go` | `TestAnIdentityIsHeldToAForm` |
| A GUID is one spelling where its connection names people by `oid`: kept in small letters, and found in either by a write, a sign-in and a directory | `server/front/front.go` | `TestAGUIDIsOneSpelling` · `TestASignInFindsAnOidInEitherSpelling` · `TestATokensOidIsTheSamePersonInEitherSpelling` · `TestADirectoryFindsSomebodyByEitherSpellingOfTheirId` |
| A front door that enrols makes nobody whose account roster would not keep: what a subject is refused for on its form is asked before anybody is made. And arrivals of one account take turns at a front door, so one new person arriving several times at once there is one person; at two front doors each is answered as that person, and whoever the other made is left and named in the log | `arrives/arrives.go` | `TestAFirstSignInThatCannotBeLinkedMakesNobody` · `TestAFirstSignInThatCannotBeLinkedMakesNobodyHereEither` · `TestSeveralArrivalsOfOneNewPersonAtOnceAreOnePerson` |
| A hostname is claimed by a record published for it, and the latest proof takes it -- written down in the trail of the tenant that held it, and never a name a file declares | `server/core/host.go` | `TestTheLatestProofTakesTheName` · `TestANameTakenIsOnTheTrailOfWhoeverHeldIt` |
| A name is written by its proof alone: its general writes, a claim's and a tenant's are not served, whatever `allow_general_writes` says | `cmd/serve.go` | `TestAGeneralWriteDoesNotWriteANamePastItsProof` |
| A claim of a name that has run out is replaced by making another, as the refusal of it says to; one still good is not, and another tenant's is not touched | `server/core/hostproof.go` | `TestAnExpiredClaimOfANameIsReplacedByMakingAnother` |
| The record is asked of the name's own zone, never of where an alias points; a name is one spelling, a hostname, and a lookup that failed says nothing of the resolver | `server/prove/prove.go` | `TestANameIsAskedOfItsOwnZone` · `TestATrailingDotIsTheSameName` · `TestANameThatIsNotAHostnameIsRefused` · `TestALookupThatFailedSaysNothingOfTheResolver` |

### What is written is held to a form

Asked of the value and not of the caller, so the deployment's own writes are
held to it too. The numbers are in [customers.md](customers.md#how-much-is-written-of-anybody).

| | written in | held to it by |
| --- | --- | --- |
| What is written of a row has a length -- a name, a note, labels, each field of a profile, `data` -- and a write past it is refused, by whichever verb | `server/core/form.go` | `TestWhatSomebodyWritesOfThemselvesHasALength` · `TestARowsNameNoteAndLabelsHaveALength` |
| A person's `data` is a message of a type roster can read, by `Add` as by `Update` | `server/core/form.go` | `TestHolderAddRefusesDataItCannotRead` |
| What a badge says is 1 to 128 bytes with no control character, compared as written, and names one person of a tenant: another's is `AlreadyExists`, naming the field and nobody. A PIN is decimal digits | `server/core/badge.go` | `TestACodeNamesOnePerson` · `TestAPinIsDecimalDigitsOfTheDeploymentsLength` |
| A refusal that says back what it was sent says the first eighty bytes of it and its length, whatever was sent and whichever verb refused it, so what a caller writes reaches neither the answer nor the log's line past that | `server/quote` | `TestARefusalQuotesWhatItWasSentToABound` |
| So nobody makes a list unanswerable by what they write of themselves: a full page of people, each at every bound, is one answer | `server/core/form.go` | `TestAListOfPeopleAtTheirLongestIsAnswered` |
| An address is 254 bytes at most and a number 64 characters | `server/front/front.go` | `TestANumberAndAnAddressHaveALength` |
| So has the rest of what a caller writes: a subject at a provider, a list of methods on a role, a key and a delegation, a connection's issuer, its scopes and every identifier. An account and a key are somebody's own to write, and a full page of either at its longest is one answer; a delegation's list is refused before a password is checked or a link spent on it | `server/core/form.go` | `TestAListOfAccountsAtTheirLongestIsAnswered` · `TestAListOfKeysAtTheirLongestIsAnswered` · `TestWhatARoleAndADelegationListHasALength` · `TestTheRestOfWhatAnAdministratorWritesHasALength` · `TestAListOfMethodsHoldsEveryMethodRosterServes` |
| An address is one spelling of one mailbox -- the plain form, at a hostname, in small letters, with nothing outside ASCII before the `@` -- by every road that writes one; what somebody types is folded and looked for | `server/front/front.go` | `TestAnAddressIsOneSpelling` · `TestAnAddressIsHeldToItsFormByEveryRoad` |
| An alias is written as it is read: a write that says one with a capital or a space at either end is refused with the spelling it would have to be, for every row that has one, by `Add`, a rename and a directory alike; a reference is exact, so what is written is what is found | `server/core/form.go` | `TestAnAliasIsWrittenAsItWillBeRead` |
| What somebody *types* is folded and then looked for: the alias and the tenant at a sign-in -- `Verify`, `Delegate`, a mailed link, roster's own -- as an address is, and a name typed at the command line or for a terminal | `server/vouch/vouch.go` | `TestASignInFoldsWhatSomebodyTyped` · `TestRostersOwnSignInFoldsWhatAnOperatorTyped` · `TestTheCommandLineFoldsANameSomebodyTypes` · `TestATerminalIsCalledWhatItsKeyWillBe` |
| And the name in a bind at the LDAP directory, for an app password as for a password; the connection is then bound as the name the tree has, which is what WhoAmI answers. What was sent as the password is a password whatever it begins with, and an app password only when it has the whole shape of a key -- which is then tried as a key and never as its owner's wrong password | `ldap/ldap.go` | `TestANameIsReadAsRosterReadsIt` · `TestAPasswordIsTriedAsAPassword` |

### A connection is one a front door can use

Asked of the deployment as of a tenant: what a row has to be to sign anybody
in is the same whoever wrote it.

| | written in | held to it by |
| --- | --- | --- |
| A connection's name is an alias, its issuer an address with a host in small letters and no query or fragment, and its client has a name | `server/core/connection.go` | `TestAConnectionsNameIsHeldToAnAliasesGrammar` · `TestAConnectionsIssuerIsAnAddress` |
| It names its people by `oid` only where the provider may issue one: not at GitHub's, and not at Google's | `server/core/connection.go` | `TestAConnectionNamesNoClaimItsProviderIssuesNone` |
| A front door asks a provider in plain `http` only at a host its deployment named (`private_hosts`) | `arrives/dial.go` | `TestAProviderIsAskedInTheClearOnlyWhereTheDeploymentNamedIt` |

### A picture is one a process can afford to render

Somebody's picture is theirs to set with no role, and a front door hands one
over at a sign-in. Either is an image roster decodes whole, so what one may be
is roster's to say and not a caller's (`server/portrait/portrait.go`).

| | written in | held to it by |
| --- | --- | --- |
| An image is at most 2 MiB and 2048 pixels a side, read from its header and refused before any of it is decoded, whoever sends it | `server/portrait/portrait.go` | `TestAPictureIsNoLargerThanTheWireSays` · `TestATooLargeImageIsRefusedBeforeItIsDecoded` |
| roster's pages (the admin console, the user console, the account app) send an image larger than 2048 pixels a side drawn to 2048 on its longer side, in the same proportions and the way up the person sees it, as JPEG; one within the bound is sent as it was picked; what is sent is still at most 2 MiB, and one over is refused at the page | `ts/lib/picture.tsx`, `ts/lib/portrait.ts` | `scripts/e2e.sh` — `ts/e2e/picture.spec.ts`, which runs alone as well: the sizes drawn, and not the drawing |
| A photograph is rendered the way up its EXIF orientation tag says it is seen, all eight of them, from a JPEG, a PNG or a WebP; no tag, or one of no meaning, is the image as stored. The bound is on the stored sides, before anything is turned, and what is turned is each rendition | `server/portrait/orient.go` | `TestAPhotographIsRenderedTheWayUpItWasTaken` · `TestTheBoundIsOnTheStoredPixels` · `TestTheOrientationOfAWebPIsRead` · `TestWhatSaysItIsATagAndIsNotIsReadAsNone` |
| The largest image there is costs a process under 96 MiB to render | `server/portrait/portrait.go` | `TestTheLargestPictureIsRenderedWithinABound` |
| A process renders two images at once. A call beyond those waits its turn for as long as it lasts, and one that ends waiting is answered as out of time, not as an image refused | `server/portrait/portrait.go`, `server/core/portrait.go` | `TestAFewPicturesAreRenderedAtOnceAndTheRestWait` · `TestACallThatEndedWaitingToBeRenderedIsNotAnImageRefused` |

### What a connection to the directory may cost

Not a call's: what `roster ldap serve` holds a connection to, which is anybody's
until it has bound ([ldap.md](../ldap.md)). Each number is a constant with its
reason beside it, in `ldap/wire`, and none is a setting but the two bounds on
connections, which are keys of `ldap:` and default to the constants.

| | written in | held to it by |
| --- | --- | --- |
| A message is at most 64 KiB from a connection that has not bound and 1 MiB from one that has, read off its header and refused there, before a byte of what it claims is read; so is a length of the indefinite form, which LDAP has not. The refusal is a notice of disconnection, `protocolError`, and the connection is ended | `ldap/wire/read.go` | `TestAMessageLongerThanARequestIsRefusedOnItsHeader` · `TestAMessageSaysItsLengthBeforeItsBytes` |
| Reading a message costs what it is long: its bytes once, however deep it nests, and a node for each of its elements, of which it has at most 16 384 | `ldap/wire/read.go` | `TestAMessageNestedAThousandDeepCostsWhatItIsLong` · `TestAMessageOfMoreElementsThanARequestHasIsRefused` |
| A filter nests at most a hundred deep. One deeper is answered `protocolError` as the search it is and reaches no directory, and the connection is ended | `ldap/wire/filter.go` | `TestAFilterNestsAsDeepAsOneIsWrittenAndNoDeeper` |
| A directory has at most 1024 connections open, and 256 from one address, an IPv6 address being counted with the /64 it is in, unless `ldap.max_conns` and `ldap.max_conns_per_addr` say otherwise; 0 or left out is the default, never no bound, `roster config` shows the default where a key is left out, and below nought is refused at start, naming the key. One more is closed with nothing said, before a TLS handshake where there is one. Clients behind one proxy or one NAT are one address and have the second bound between them | `ldap/wire/listen.go`, `cmd/consumers.go`, `cli/ldap.go` | `TestAConnectionOverTheBoundIsClosedAtOnce` · `TestADeploymentSaysHowManyConnectionsAreHeld` · `TestHowManyConnectionsTheDirectoryHoldsIsAKeyOfTheFile` |
| A connection that has not bound has thirty seconds for each thing it says, the first included; one that has bound may sit idle five minutes | `ldap/wire/listen.go` | `TestAConnectionThatHasNotBoundHasLessTimeToSpeak` |
| An accept that fails for a moment -- the process out of descriptors -- is waited out and asked again. A listener that is broken ends the directory, and under `roster serve` ends roster, as a consumer's broken listener does there | `ldap/wire/listen.go`, `cli/ldap.go` | `TestTheListenerGoesOnAfterAnAcceptThatFails` |
| A connection that has bound has at most a hundred searches running at once; one more is answered `busy` (51) and reaches no directory. One that has not bound has one thing going at a time: its search is answered before its next message is read | `ldap/wire/flight.go` | `TestASearchOverWhatAConnectionHasInFlightIsAnsweredBusy` · `TestAConnectionThatHasNotBoundHasOneThingGoingAtOnce` |
| What a connection has in flight ends with it: a client that hangs up, and one that does not read what it asked for within thirty seconds a message, is let go and its searches told to stop | `ldap/wire/wire.go` | `TestAClientThatHangsUpEndsItsSearch` · `TestAClientThatDoesNotReadIsLetGo` |
| An abandon reaches its search however soon after it is sent, and StartTLS is refused beside one: a search is counted in before it is started | `ldap/wire/flight.go` | `TestAnAbandonSentWithItsSearchReachesIt` · `TestStartTlsIsRefusedBesideASearch` |
| A bind ends what the connection had in flight before the directory is asked, and the directory has thirty seconds to answer it | `ldap/wire/wire.go` | `TestABindEndsWhatIsInFlight` · `TestABindHasADeadlineOfItsOwn` |
| A request's identifier is an INTEGER from one to `maxInt`, and not that of a search still running on the connection. One that is not is told so in a notice of disconnection, `protocolError`, and the connection is ended: no answer under it could be told from an answer to another request | `ldap/wire/message.go` | `TestAMessageIdentifierIsOneARequestMayHave` |
| A search stops being in flight when its answer is written: a client that has the answer finds the identifier free, and StartTLS not refused for it | `ldap/wire/flight.go` | `TestASearchIsCountedOutByItsAnswer` |
| A search's scope is an ENUMERATED and its size and time limits are INTEGERs of at most `maxInt`; anything else standing where one goes is `protocolError`, and the connection goes on | `ldap/wire/message.go` | `TestAFieldOfASearchIsWhatItsGrammarSays` |
| A name is read as it was written: of white space, only a space nobody escaped is dropped from around its parts | `ldap/dn.go` | `TestAValueIsReadBackAsItWasWritten` |

### What a request to the SCIM endpoint may cost

Not a call's: what `roster scim serve` holds for a request, which is anybody's
until its key is accepted ([scim.md](../scim.md)). The clocks and the body's
bound are constants with their reason beside them, in `cli/scim.go` and `scim`;
how many requests are worked on at once is `scim.concurrency`.

| | written in | held to it by |
| --- | --- | --- |
| A request's headers have ten seconds to arrive and 64 KiB to be said in, and a connection may sit idle two minutes; nothing bounds the answer | `cli/scim.go` | `TestTheEndpointsListenerHasClocks` |
| Nothing of a body is read before its key is accepted: under no key, or a key nobody has, the answer is `401` at once and the connection ends with it | `scim/scim.go` | `TestNothingOfABodyIsReadUnderNoKey` |
| A body is read once its key is accepted and before a turn is taken: it has thirty seconds and a megabyte, `408` and `413` past them, and one that is slow to come holds nothing anybody else waits for | `scim/scim.go` | `TestABodyIsWaitedForOutsideATurn` · `TestABodyPastTheBoundIs413` |
| A turn is a tenant's: `scim.concurrency` requests of one tenant's directory are worked on at once, four unless it says, and one tenant's requests do not hold another's turns. Asking roster who a key is, for a key not remembered, is held to the same number for the process. A number below nought is refused at start | `scim/scim.go`, `cmd/consumers.go` | `TestOneTenantsRequestsDoNotHoldAnothersTurns` · `TestAConcurrencyBelowNoughtIsRefusedAtStart` |
| Reading a filter, or the filter in a PATCH path, costs what it is long: it is read in one pass, whatever it says, and takes and refuses what it did | `scim/filter.go` | `TestAFilterIsReadInOnePass` · `TestWhatAFilterTakesIsWhatItTook` |
| What anybody can cause leaves no line of the endpoint's log: a bearer that cannot be a key is `401` and roster is not asked, a path asked by a method it does not take is `405` with `Allow`, and an asker who hangs up is written nothing. What a write named and is not kept is logged by the attribute's name and never by what a path said of it | `scim/scim.go`, `scim/errors.go` | `TestABearerThatIsNoTokenIsRefusedAndSaysNothing` · `TestAMethodAPathDoesNotTakeIs405` · `TestAnAskerWhoHangsUpIsNoError` · `TestTheLogNamesAnAttributeAndNotWhatAPathSaid` |

### One tenant is not reached from another

| | written in | held to it by |
| --- | --- | --- |
| Every read and write is of the caller's tenant | `cmd/policy.go` | `TestTheTenantWallStillApplies` · `TestNoFilterCarriesARowFromAnotherTenant` · `TestWhereFromAnswersACallerOfItsOwnTenant` |
| A reference to another tenant's row names nobody | `server/core/tenant.go` | `TestNamingSomebodyInAnotherTenantNamesNobody` · `TestAnEdgeIsNotAWayThroughTheWall` |
| A row's edges are all of one tenant | `server/core/tenant.go` | `TestATeamCannotBeInAnotherTenantsSite` · `TestAClaimDoesNotCrossATenant` |
| No key or way in is minted into another tenant | `server/core/apikey.go` | `TestAKeyIsNotMintedIntoAnotherTenant` · `TestNobodyMintsAWayIntoAnotherTenant` |
| The Login App's own key, as itself, is told which tenant a name is and hears who was signed out, and reads no tenant's row: what a tenant is called it reads as the holder that tenant nominated | `cli/login.go` | `TestTheProvisionedKeyIsNarrowerThanTheRole` · `TestTheLoginAppsKeyReadsATenantAsWhoThatTenantNominated` |
| Nobody is told what another customer may call | `server/core/holder.go` | `TestNobodyIsToldWhatAnotherCustomerMayCall` |
| Nor which tenants the LDAP directory serves, by trying names at it: a bind that does not work is answered by the kind of secret it sent and nothing of the name, under a suffix that is served as under one that is not, and an app password is asked about whatever the name | `ldap/ldap.go` | `TestABindIsAnsweredTheSameWhicheverTenantItGuessed` |
| Nor who a card is, nor who is suspended, erased or of a closed tenant, nor who is of which site, by trying cards at a station: `BadgeService/Verify` answers each as it answers a code nobody has, at the same cost, and says `locked` only of a badge that is | `server/core/badge.go` | `TestEveryBadgeThatOpensNothingIsOneAnswerAtOneCost` |
| A suffix of the directory's is one tenant's: two given one do not start, naming both. A tenant renamed while the directory runs keeps the suffix it had until a restart, and its people bind there by password as by app password | `ldap/ldap.go` | `TestTwoTenantsAreNotGivenOneSuffix` · `TestATenantRenamedUnderTheDirectoryStillBindsByPassword` |

### What a file declares is the file's

| | written in | held to it by |
| --- | --- | --- |
| A row a file declares is read-only at every port: not edited, not renamed, not erased, not narrowed, not widened. Signing a declared holder out everywhere edits nothing of it, and is not refused | `server/core/declared.go` | `TestARowAFileDeclaredIsWrittenFromThere` · `TestARowAFileDeclaresIsNotRenamed` · `TestADeclaredRoleIsNobodysToNarrow` · `TestADeclaredRoleIsNobodysToWiden` · `TestAFrontDoorsOwnRowsAreDeclared` |
| A declared tenant is the file's in part: its `name`, `desc` and labels, and each key of `config` the entry says, are refused a change at a port, naming the field and the file; a key of `config` the entry leaves out is the tenant's own to write by whoever may call `TenantService/Update`, and a field sent with the value it has is no change. Which keys the entry says is on the row, `roster.declared.config`, written each time the file is applied, so a key taken out of the file is the tenant's from the next start with the value it had; a declared tenant without that label, written by a build before it, is the file's whole until its next start. The box writes every field but the alias | `server/core/tenant.go` | `TestADeclaredTenantRefusesWhatItsFileSaysAndNoMore` |
| A file declares a row of the tenant it names, and takes nobody else's | `cmd/resources.go` | `TestAFileDeclaresANameOfItsOwnTenant` |
| A declared tenant that says its `id` is made under it where nobody of its alias is there, and is applied as any other where it is there under it; a tenant's identifier is not changed, so another than its own, or one another tenant has, is refused at that row naming the alias and both identifiers, by a run and a dry run alike, and one that is not a tenant's identifier is refused where the file is read | `cmd/resources.go` | `TestADeclaredTenantIsMadeUnderTheIdentifierItSays` · `TestADeclaredTenantsIdentifierIsNotChanged` · `TestADeclaredTenantsIdentifierIsOneRosterMakes` |
| A declared row is what the file says: a key left out is empty, but for a tenant's `config`, whose keys left out leave the setting. Two entries that declare one row are refused, naming both, before anything is written, and a file applied twice writes nothing the second time | `cmd/resources.go` | `TestAKeyLeftOutOfADeclaredRowIsEmpty` · `TestTwoEntriesThatDeclareOneRowAreRefused` · `TestAFileAppliedTwiceWritesNothingTheSecondTime` |
| A dry run of a resources file writes no row and alters no table, on either plane: the provisioner is looked up and not made, and neither database is migrated | `cli/resources.go` | `TestADryRunWritesNothing` |
| A dry run of a resources file says of each row what the run would say, a refusal as much as a write, in the run's words and with its exit status: each row goes through every rule its write is held to and stops short of the write alone. What only the writes ahead of a row can answer -- what is asked of a tenant an earlier row adds, and of a connection that provisions where an earlier row moves which does -- is said under the row, `not asked yet: …`, and neither refused nor promised | `cmd/resources.go` | `TestADryRunRefusesWhatARunRefuses` · `TestADryRunSaysWhatOnlyTheWriteCanAnswer` |
| `resources apply` prints one line a row, `<sign> <Kind> <name>`, with the keys that change after a `~`, and prints what it did before an error | `cli/resources.go` | `TestWhatResourcesApplyPrints` |
| A front door's provisioner takes only what it made: a holder or a role of its name without its own label is the tenant's, bound or not, and is skipped and said. A role already as it should be is not written | `cli/provision.go` | `TestAProvisionerTakesOnlyWhatItMade` · `TestAProvisionerWritesARoleOnlyWhenItDiffers` |
| A resources file is read strictly: a key nothing reads, and a kind nothing applies, are refused by file and line before anything is written; a file that declares nothing is said | `cmd/resources.go` | `TestAResourcesFileIsReadStrictly` · `TestAFileThatDeclaresNothingIsSaid` |
| A connection's `secret_ref` is a reference, a scheme, a colon and the rest, from a file, at the box and over the wire alike; one with no scheme is refused without being said back, and reaches no row and no trail | `server/core/connection.go` | `TestASecretRefIsAReferenceOnEveryRoad` |
| Nobody at a port says a file declared a row | `cmd/undeclared.go` | `TestNobodyAtAPortSaysAFileDeclaredARow` |
| A file does not close a tenant and does not bring one back: what it declares of a tenant that is closed or destroyed, and under one, is left as it is, and the log says at each start which files still declare it. The server starts | `cmd/resources.go` | `TestAFileDoesNotBringATenantBack` |
| A declared tenant is not renamed, at the box either: its alias is what its file finds it by | `server/core/tenant.go` | `TestADeclaredTenantIsNotRenamedAtTheBox` |

### What is gone grants nothing

| | written in | held to it by |
| --- | --- | --- |
| An erased role, an erased team | `cmd/policy.go` | `TestAnErasedRoleGrantsNothing` · `TestATeamErasedHandsOutNothing` |
| And an erase writes the row it names and no other: what hung on it -- a place on the team, in the group or the site, a binding, a relation -- is still listed, pointing at something that is not read | `server/bare` | `TestWhatHungOnSomethingErasedIsStillListed` |
| A group erased is shown to no client: an exposure of it is `NotFound`, *Group not found*, at every port, as a read of it is | `server/core/group.go` | `TestAGroupThatIsGoneIsNotExposed` |
| A site is erased when nothing is in it | `server/core/tenantwide.go` | `TestASiteIsErasedWhenNothingIsInIt` |
| And when two act at once: of an erase and a team, a role, a group or a binding put in the site in the same moment, one is refused; and what is in a customer's site is counted at the operators' port too | `server/core/tenantwide.go` | `TestASiteIsErasedWithNothingInItByTwoCallersAtOnce` · `TestAnOperatorErasesASiteWhenNothingIsInItToo` |
| Somebody suspended, somebody erased, a tenant closed: no credential of theirs works, and a stream they left open ends | `cmd/auth.go` | `TestASuspendedHolderReachesNothing` · `TestAnErasedHolderIsStoppedAtTheWire` · `TestAClosedTenantLetsNobodyIn` · `TestAStreamLeftOpenIsAskedAgainWhoOpenedIt` |
| And a server that could not ask is not somebody stopped: a stream is ended only where asking again says its caller is not who they were, may not call this, or may not see it (`Unauthenticated`, `PermissionDenied`, `NotFound`). A store that does not answer one asking leaves the stream open, and it is asked again next time | `cmd/askedagain.go` | `TestAStoreThatDoesNotAnswerOnceEndsNoStream` |
| And asking again is not use: a session whose only activity is an open stream ends at its idle deadline, and the stream is cut then, as its handshake said; a call is use, and moves the deadline as it did. A key, a delegation and a certificate are asked again as a call asks them | `cmd/serve.go` · `cmd/admin.go` | `TestAskingAnOpenStreamAgainIsNotUseOfItsSession` |
| A session keeps when its person signed in (`Session.date_authenticated`, payday's `DateAuthenticated`): set where roster's own sign-in is finished, at its last step, and moved by nothing that uses or rechecks it | `server/session/session.go`, `server/console/console.go` | `TestASessionKeepsWhenItsPersonSignedIn` |
| And what they may call is nothing, whoever asks: `HolderService/Reaches` of somebody suspended, or of somebody whose tenant is closed, answers no method, to a deployment key outside the tenant too; a tenant reopened answers what it did | `server/core/holder.go` | `TestSomebodyInAClosedTenantReachesNothing` |
| Nor does a connection of the LDAP directory's that they bound before: a search on one roster has not been asked about for five minutes asks whether whoever bound it would still be let -- an app password by bearing it again, a password's person by whether they are suspended, erased, or signed out everywhere since they bound -- and a connection whose binder would not is nobody's from then on, answered *bind first* as one that never bound is. A roster that cannot say is not somebody stopped. One call each time the clock runs out, and not one a search | `ldap/ldap.go` | `TestAConnectionIsWhoeverBoundItForAsLongAsTheyStillStand` · `TestAConnectionWhoseBinderStillStandsCostsOneCallAClock` · `TestWhatAHandlerKeepsOfABindIsTheConnections` |
| And a roster that cannot be asked is not a wrong password at the directory either: a bind made while it is unreachable, failing or held to a rate is answered `unavailable` or `busy`, and a search the same, in the directory's own words and never the transport's, which name where roster is dialed | `ldap/ldap.go` | `TestRosterBeingAwayIsNotAWrongPassword` |
| Every bind at the directory is one line of its log -- the client's address, the tenant by its identifier, the kind of secret, how it ended -- at one level whatever was sent, and so is a connection ended because its binder was stopped. No line holds what a client sent: no name, no password, no key | `ldap/ldap.go` | `TestABindIsOnTheLog` · `TestNoLineOfTheLogHoldsWhatAStrangerSent` |
| Somebody suspended has been since they were first suspended: suspending them again moves nothing but whose suspension it is | `server/core/holder.go` | `TestASecondSuspensionKeepsTheFirstMoment` |
| Nothing is written into a tenant that is destroyed, by anybody: no row of a kind that names its tenant is added under it, and what it says about itself is not written back. Its alias given back and an operator's hold are still written on its row. A closed tenant is still the deployment's to write in | `server/core/tenant.go` | `TestNothingIsWrittenIntoATenantThatIsGone` |
| Nor by roster's own front doors, which pass a tenant that is being destroyed by at start | `cli/login.go` | `TestAFrontDoorIsNotAnsweredInATenantThatIsGone` |
| Somebody erased whom a policy file names is granted nothing by it, and the file is still one a server starts on: the log says who to take out of it, at a start and again when who they are changes. A subject no row has is a file that is refused | `cmd/policy_file.go` | `TestSomebodyErasedDoesNotStopTheDeploymentFromStarting` · `TestFilePolicyJoinsEveryPermissionReader` |
| What ends every sign-in of somebody's -- a password issued or changed, *sign out everywhere* -- ends a link out for them and a sign-in half made, a tie included; a link that confirms an address is not ended, and confirms nothing for somebody who may not sign in | `server/vouch/link.go` | `TestALinkEndsWithWhatEndsASignIn` · `TestASignInBegunBeforeEverythingWasEndedDoesNotFinish` · `TestALinkOfSomebodyErasedIsOneThatWasNeverThere` |
| A nomination ended ends the delegations minted as the holder it named, where nobody signs in as that holder: a token the app handed another by `Exchange` is *no such token* at the next `Introspect` | `server/core/nomination.go` | `TestEndingANominationVoidsTheTokensTheAppMinted` |
| Nor does an app in front hear otherwise, nor a key whose holder is the deployment's own; and an app suspended or erased in a tenant acts as nobody there, whatever delegation it holds | `server/keys/delegate.go` | `TestASuspendedPersonIsSuspendedInFrontOfEveryApp` · `TestAnErasedHoldersKeyStandsForNobody` · `TestADelegationStopsWithItsAppsStandingInTheTenant` |
| Nothing of somebody erased is read, by naming them or through a row that outlived them | `server/bare/holder.g.go` | `TestNothingOfAnErasedHolderIsReadableByNamingThem` · `TestNothingOfAnErasedHolderIsReadableThroughARowThatOutlivedThem` |
| What is written about somebody is theirs: a key's alias and description, a credential's name, the labels of a binding, a relation and a nomination, and a nomination's name are on the trail at no level, are left out of its digest, and are answered by the row to whoever may read it. Every field of every entity says whether it is somebody's; why a tenant is held says it is not, and is on the trail in words. Which fields are declared somebody's, and which a verifier, is a list in a test, so that a declaration turned the other way is a line of a diff | `proto/app/` | `TestEveryFieldSaysWhetherItIsSomebodys` · `TestWhatIsWrittenAboutSomebodyIsNotOnTheTrail` · `TestWhatIsDeclaredPersonalOrSecretIsThisList` |
| Nor does a binding somebody erased left hanging hold a provisioner's name: a role bound only to a holder that was erased is bound to nobody, and `roster scim provision` -- or a front door's -- goes on as it does the first time | `cli/provision.go` | `TestProvisionAfterTheDirectorysHolderWasErased` |
| Somebody forgotten is a row that says nothing its schema declares personal: no name, no profile, no picture, and nothing their directory called them | `server/forget/forget.go` | `TestSomebodyForgottenIsABlankRow` |
| Somebody forgotten has no badge: what it says is personal, and a forgotten person opens no station | `server/forget/forget.go` | `TestAForgottenPersonHasNoBadge` |
| A link that names an address is destroyed with the address: a claim of one whose holder is forgotten signs nobody in | `server/forget/forget.go` | `TestALinkThatProvesAnAddressGoesWithTheAddress` |
| A restore gives back the account and not the sign-ins: everything issued to somebody before it is void, as after *sign out everywhere*, whoever erased them; a key is not ended by it, and is revoked while its holder is erased | `server/forget/forget.go` | `TestARestoreGivesBackTheAccountAndNotTheSignIns` · `TestAPersonLeavesWhereTheirTenantOffersIt` · `TestARestoreIsHeardAsItIsMade` |
| A name an erase freed is whoever has it now: a restore of the one who left is refused, saying who that is, by identifier and with no name printed, and what makes way | `server/forget/forget.go` | `TestARestoreSaysWhichNameIsTaken` · `TestARestoreSaysWhenTheirDirectoryCallsSomebodyElseThatNow` |
| Nobody is restored into a tenant that is destroyed: an account is somebody of a tenant | `server/forget/forget.go` | `TestNobodyIsRestoredIntoATenantThatIsDestroyed` |
| A hold on a tenant stops it being destroyed, its people being forgotten on the clock and its alias being given back, by the clock as by hand, and keeps what the trail has of it. It does not stop somebody of it being forgotten by name: their rows go, the trail's lines about them stay until it lifts, and the command says so. Nor does it stop the tenant's grace, which `roster hold place` says of a closed tenant | `server/forget/hold.go` | `TestForgettingSomebodyByNameUnderAHoldSaysWhatAHoldKeeps` · `TestAHoldOnADestroyedTenantKeepsItsAliasOnTheClockToo` · `TestAHoldPlacedOnAClosedTenantSaysItsGraceRunsOn` |
| `roster forget` with no name is every loop `serve` runs for it, once: people, consents, tenants, aliases and what the trail is owed. What fails is said and does not stop the rest, and the command answers with it at the end | `cli/forget.go` | `TestRosterForgetDoesWhatTheLoopsDo` |
| A forget made on the clock is made of somebody who is still due when it destroys them: whoever was restored, or whose tenant was held, after the pass read its list is left as they are, and so are their consents | `server/forget/forget.go` | `TestAPassLeavesWhoeverWasRestoredAtOnce` · `TestAPassForgetsNobodyOfATenantHeldAtOnce` · `TestAPassOfConsentsLeavesThoseOfSomebodyRestoredAtOnce` |
| A restore and a forget of one person at once leave them forgotten or back, and never between: whichever comes second is refused, saying what the first did | `server/forget/forget.go` | `TestARestoreAndAForgetOfOnePersonAtOnceLeaveThemWhole` |
| Nothing is written for somebody forgotten: a row of any kind that names a person is refused when they were forgotten while it was being written, and none is left on them | `server/forget/nobody.go` | `TestNothingIsWrittenForSomebodyForgottenAtOnce` · `TestNobodyForgottenIsBoundByTwoCallersAtOnce` |
| What a forget still owes the trail -- above all the lines a legal hold kept, once it lifts -- is paid in every deployment, by `serve` on a clock and by `roster forget` with no name, whether or not the trail has a retention window; and paying it destroys nothing else | `server/forget/owed.go` | `TestWhatTheTrailOwesIsPaidWhereItIsKeptForEver` · `TestRosterForgetPaysWhatTheTrailOwes` |
| Somebody who deletes their own account is told what is done: forgotten from a date and not on it, brought back until the pass that forgets them, put off by a legal claim, and what is kept past it -- what they agreed to, and the record by identifier | `account/account.go` | `TestSomebodyWhoLeavesIsToldFromWhenAndWhatIsKept` · `TestMeLeaveSaysFromWhenAndWhatIsKept` |
| Nobody of the control plane is forgotten, restored or held: an operator erased is not brought back and what was theirs stays, and the erase says so before it is made | `cli/control.go` | `TestAnOperatorErasedIsSaidToBeKeptAndNotBroughtBack` |
| The log of somebody erased arriving at a front door names their holder by identifier and nothing of theirs at a provider | `arrives/arrives.go` | `TestTheLogOfSomebodyErasedArrivingNamesNoSubject` |
| A tenant's destruction that stopped is finished by the next pass of the sweep, wherever it stopped: a stamped tenant is found by what is left of it, and what is written into one afterwards is taken too | `server/forget/tenant.go` | `TestADestructionThatStoppedAfterItsLastPersonIsFinished` |
| A destroyed tenant's alias is freed when its hold is over, whatever the alias is | `server/forget/tenant.go` | `TestAnAliasThatBeginsGoneIsFreedOnTheClock` |
| Somebody erased is not read: a reference that names them reaches no row, and a row that outlived them is read without them -- their identifier, and nothing of who they were. What outlived them is still the tenant's to list, filtered to them too: their addresses, their numbers and their accounts at providers, until an administrator erases each or they are forgotten | `server/bare/holder.g.go` | `TestNothingOfAnErasedHolderIsReadableByNamingThem` · `TestNothingOfAnErasedHolderIsReadableThroughARowThatOutlivedThem` · `TestAnAdministratorLetsGoOfWhatSomebodyErasedHolds` |
| An erase stamps the person alone. Their alias comes free at once; their addresses and their accounts at providers stay theirs until they are forgotten, for a restore to give back. A claim that reaches them reaches nobody, as one nobody has | `server/vouch/delegate.go` | `TestAClaimOfSomebodyErasedReachesNobody` |
| Arriving at a front door by the account they had, or verified at an address they proved, they are told the account was deleted and that an administrator brings it back or lets it go, under every `enrol`: nobody is made in their place, and an address the provider did not check is told nothing | `arrives/arrives.go` | `TestSomebodyErasedIsToldTheirAccountWasDeleted` · `TestSomebodyErasedIsToldTheirAccountWasDeletedHereToo` |
| What they still hold is let go by whoever could have taken it while they were there -- an address, a number, an account at a provider, which is nobody's last way in -- and is then somebody else's to have | `server/core/identity.go` | `TestAnAdministratorLetsGoOfWhatSomebodyErasedHolds` |
| A name erased answers nobody at roster's own sign-in, a closed tenant's says so, and a request that names two is about neither; a front door may go on answering for a name it resolved for up to a minute, and the Login App then asks again which tenant the name is and what that tenant's alias is | `cmd/hosted.go`, `login/at.go` | `TestANameErasedAnswersNobodyAndANameMovedAnswersWhoHasIt` · `TestRostersOwnDoorReadsANameAsAFrontDoorDoes` · `TestANameThatMovedSignsInTheTenantItMovedTo` · `TestATenantsNewAliasSignsItsPeopleInOnceAMinuteHasPassed` |
| A loopback redirect says nothing about the tenant: `http` at `127.0.0.1` or `[::1]`, on any port, is read as a flow that named no redirect, and the client's registration answers with its one host that is not a loopback address; with loopback addresses alone it is about nobody, and `roster login doctor` counts none of them. `localhost` is a name like any other | `login/at.go`, `login/doctor.go` | `TestACommandLinesLoopbackRedirectIsTheTenantItsClientRegistered` · `TestALoopbackAddressIsNeverATenantsHost` · `TestLocalhostIsANameATenantAnswersAt` · `TestADeviceWhoseClientRegisteredALoopbackAddressToo` · `TestDoctorCountsNoLoopbackAddressAsATenant` |
| Nor is somebody whose sign-in ended named to the issuer: the Login App asks roster who is there before it tells Hydra, answers a login challenge only with the sign-in made at it, and grants no consent for a subject it cannot read, whatever the client asked for | `login/login.go` | `TestAnAcceptAsksRosterWhoIsThere` · `TestASignInAnswersOnlyTheChallengeItWasMadeFor` · `TestASessionOfOneTenantDoesNotAnswerAnothersChallenge` · `TestAConsentWhoseSubjectCannotBeReadIsRefused` |
| A session a front door ends is ended at roster: the delegation it held is revoked in the session's own tenant, whichever request ended it; and a sign-out through the issuer ends only the session of whoever it is about | `frontdoor/frontdoor.go` | `TestEveryEndingRevokesTheDelegation` · `TestASessionIsEndedInItsOwnTenant` · `TestASignOutEndsOnlyItsOwnSubjectsSession` |
| What ends somebody's sign-ins at roster ends them at the issuer the Login App fronts, where an instance of it heard: carried to Hydra until Hydra takes it, once, and ahead of the same person's next sign-in. One made while no instance listened for more than ten minutes is not carried: a refresh token for them then lives until its lifetime, and a browser Hydra still remembers is asked for the form all the same | `login/sync.go` | `TestSigningSomebodyOutEverywhereReachesHydra` · `TestASignOutHydraWouldNotTakeIsTriedUntilItDoes` · `TestASignOutActedOnLongAgoIsNotActedOnAgain` · `TestAStreamThatCameBackSignsNobodyOutAgain` · `TestASignOutMadeWhileNobodyListenedIsCarried` · `TestASignInIsToldToHydraAfterTheForgettingItFollows` · `TestABrowserThisAppForgotIsAskedAgain` |
| An app that follows roster's stream with `standing` or `reach` hears every write made once roster said the stream listens -- its header, sent when roster has subscribed the stream and with nothing else -- and believes nothing it was told before then | `server/sync/sync.go` · `standing/follow.go` · `reach/follow.go` | `TestAStreamSaysWhenItListens` · `TestTheFollowerForgetsWhenTheStreamListens` |
| And what `standing` and `reach` answer an app, handed to the app's own caller as it is, is a refusal in the package's words and never roster's or the transport's, which name where roster is dialed: `Unauthenticated` for a session refused, `PermissionDenied` for a method denied, `Unavailable` for a roster that could not be asked -- one that did not answer within five seconds among them | `standing/standing.go` · `reach/reach.go` | `TestWhatIsAnsweredCanBeHandedToACaller` · `TestARosterThatDoesNotAnswerCouldNotBeAsked` |

### What a directory may do

A tenant's directory holds a key, and a key on the internet is what these are
written against (`server/core/directory.go`). The last four are not limits:
they are what the key reaches past the people it makes and signs in, which is
decided, and which a tenant gives whoever holds it.

| | held to it by |
| --- | --- |
| It makes people, and only new ones; somebody already here is matched and not made again, and a create that meets the person it was making finishes them rather than make a second | `TestADirectoryMakesPeopleAndOnlyNewOnes` · `TestSomebodyAlreadyHereIsMatchedAndNotMadeAgain` · `TestACreateThatMeetsThePersonItWasMakingFinishesThem` |
| It suspends who signs in through its connection, and lifts only a suspension it made. Its word that somebody left is written before anything said beside it, and stands though the rest is refused; its word that they are back is written after | `TestADirectoryLiftsOnlyItsOwnSuspension` · `TestTheDirectoryDoesNotLiftAnOperatorsSuspension` · `TestSomebodyMatchedIsNotSuspendedByTheirDirectoryUntilTheyAreLinked` · `TestADirectorysWordThatSomebodyLeftIsWrittenFirst` |
| An operator's suspension that answered OK stands, whatever the directory says at the same moment: what the directory says of somebody's standing is read, decided and written as one act, behind a lock on their row | `TestADirectorysWordAndAnOperatorsSuspensionAtOnce` |
| What it says it calls somebody already here -- its id for them, their address -- is kept beside them and believed by nothing: no rule reads it and nobody signs in by it | `TestWhatADirectorySaysIsKeptAndBelievedByNothing` |
| It says nothing of itself: what it calls somebody is refused of the caller's own row, whoever holds the verb. And what an operator links from what it said is people: `roster scim adopt` leaves out a holder an app acts as, says so, and never links it | `TestADirectorySaysNothingOfItself` · `TestAdoptListsPeopleAndNotWhatAnAppActsAs` |
| It provisions through one connection a tenant, when two are marked at once too, and through its organisation's own door | `TestATenantProvisionsThroughOneConnection` · `TestTwoConnectionsAreNotMarkedAtOnce` · `TestADirectoryProvisionsThroughItsOrganisationsOwnDoor` |
| Who has an account at that connection is its to say: nobody writes themselves one there, and one for somebody already here takes `IdentityService/Add` held across the tenant, which a front door that saw them sign in holds | `TestADirectoryFindsNobodyByAnAccountTheyWroteThemselves` · `TestAFrontDoorLinksSomebodyAtTheConnectionTheirDirectoryProvisionsThrough` |
| Nor does anybody take their own away there, or move one, and so leave their directory's hands: an erase, an *unlink* and a move each take their verb held across the tenant, not a grant made in a site | `TestSomebodyDoesNotTakeThemselvesOutOfTheirDirectorysHands` · `TestAnAccountAtTheDirectorysConnectionIsTakenAwayAcrossTheTenant` |
| It writes the numbers of whoever holds no more than its key does | `TestADirectoryLeavesTheNumbersOfSomebodyWiderThanIt` |
| Its writes stop at once when its connection stops provisioning: what the SCIM endpoint remembers of a key, for a minute, is for reads, and a write asks again which connection provisions | `TestAWriteAsksAgainWhichConnectionProvisions` · `TestAReadInsideTheMinuteAsksRosterNothingAboutTheKey` |
| Of a group it made, `members` names only people it answers; a list of members it sends is written whole or not at all; and it takes somebody out by their place, so a restore does not put back who it took out. A `remove` takes out who it names, and everybody only where it names no list at all | `TestMembersNamesWhomTheEndpointAnswers` · `TestARefusedListOfMembersChangesNothing` · `TestSomebodyErasedIsTakenOutOfAGroup` · `TestARemoveOfMembersTakesOutWhoItNames` |
| It takes over no group an operator made: a group it names alike is another, under the alias and a suffix where the alias is taken. A name one of its own groups has is refused to a create and to a rename alike | `TestADirectoryChangesTheGroupsItMadeAndNoOther` · `TestTwoOfADirectorysGroupsWhoseNamesMakeOneAliasAreTwoGroups` · `TestAGroupIsNotRenamedToWhatAnotherIsCalled` |
| It writes the profile of anybody of the tenant no file declares, an administrator's among them, and who they report to | `TestADirectorysKeyWritesTheProfileOfAnybodyNoFileDeclares` |
| It makes groups, manages the ones its holder made, puts anybody of the tenant in them, and erases them with what was bound to them | `TestADirectorysKeyPutsAnybodyOfTheTenantInTheGroupsItMakes` |
| It reads every person's addresses, accounts at providers and numbers | `TestADirectorysKeyReadsEveryPersonsAddressesAccountsAndNumbers` |
| The directory is whoever holds these verbs: nothing ties them to the key `roster scim provision` minted, except that only the holder who made a group manages it | `TestTheDirectoryIsWhoeverHoldsItsVerbs` |

### What a directory over LDAP says

`roster ldap serve` reads with a key and writes nothing. These are what a
client configured against it relies on ([ldap.md](../ldap.md)).

| | written in | held to it by |
| --- | --- | --- |
| Somebody is in the directory whatever became of a group or a team they were in: a place in something erased is not named, and nothing else about them changes | `ldap/groups.go` | `TestSomebodyIsInTheDirectoryWhateverBecameOfAGroupTheyWereIn` |
| A name in a filter is compared as a name: `memberOf`, `member` and `manager` match however the name is spaced or capitalised, so a filter that keeps a group out keeps it out. A value that is not a name matches nobody, and neither does its `!` | `ldap/entry.go` | `TestANameIsComparedAsAName` |
| Somebody is called there what a token calls them: `cn` and `sn` are the display name, else the name they were added with, else the alias, one value and never missing; `displayName` is a token's `name` exactly, and absent where a token says none. Somebody renamed is found by the new name | `ldap/people.go` | `TestSomebodyIsCalledWhatATokenCallsThem` |
| The first `mail` is the address a token's `email` says: the addresses somebody proved, in the order they proved them, and none that nobody proved | `ldap/people.go` | `TestTheFirstMailIsTheAddressATokenSays` |
| A machine is not a person there: a holder a file or a provisioner declared, and the holder the directory is answered as, have no entry, are no group's `member` and nobody's `manager`. A tenant's first administrator is a person | `ldap/people.go` | `TestAMachineIsNotAPersonInTheDirectory` |
| Nor is an app's holder: the holder `roster app install` makes or takes with `--adopt` carries `roster.app`, the app's name, put back by a second run and left by `uninstall`; the directory, the SCIM endpoint and `roster scim adopt` leave it out as they leave out a front door's, by one test of both labels, and `Tell` of it is refused at a port as of a declared row; and nobody at a port writes it, on their own row or off an app's | `cli/app.go`, `rstr/holder.go`, `cmd/undeclared.go`, `server/core/directory.go` | `TestAnInstalledAppsHolderSaysItIsAnApps` · `TestAnAppsHolderIsNotAPersonInTheDirectory` · `TestTheEndpointSpeaksOfNoAppsHolder` · `TestAdoptListsNoHolderAnAppIsInstalledAs` · `TestWhatADirectorySaysIsKeptAndBelievedByNothing` · `TestNobodyAtAPortSaysAHolderIsAnApps` |
| A filter means the same whether or not it is the read roster is asked: an employee number minds case in both, and a value with nothing in it answers nobody, with success | `ldap/entry.go` | `TestAnEmployeeNumberMindsCase` · `TestAFilterThatAsksForNothingAnswersNobody` |
| What stays the same about somebody there is `entryUUID`: a rename moves their `uid` and their DN and leaves it, and a name an erase freed is the next person's with another | `ldap/people.go` | `TestAClientKeysOnEntryUUID` |
| Its tree lists every node it answers: each entry is among the children of the one above it, the suffix's own `ou=teams` included, and a subtree search of a name holds the name | `ldap/search.go` | `TestTheTreeListsEveryNodeItAnswers` |
| A page there is no bigger than the client asked, whatever part of the tree it is of, and no page is empty but the last. A size limit is of the whole search, over however many pages it is read in, and a page of zero with a cookie ends the paging. A cookie is kept nowhere but in the client's hands, and reads only the tenant its presenter is bound in | `ldap/search.go` | `TestAPageIsNoBiggerThanWasAsked` · `TestNoPageIsEmptyButTheLast` · `TestASizeLimitIsOfTheWholeSearch` · `TestAPageOfNothingEndsThePaging` · `TestACookieIsWhereRosterWasReadTo` |
| A lookup there costs what it reads, and so does what it leaves on the access record: a sign-in by name, by address, by the two in an `or` or by `entryUUID` is one or two reads of roster whatever the tenant's size, and none of anybody else; a filter that keeps nobody reads none of anybody's lists; a page of a hundred people is four calls of each list it needs | `ldap/people.go` | `TestALookupCostsWhatItReads` · `TestAnOrAnswersEverybodyOnce` |

### What only the deployment writes

| | written in | held to it by |
| --- | --- | --- |
| Which of the deployment's secrets a connection sends, and to which issuer | `server/core/connection.go` | `TestAConnectionsSecretGoesWhereTheDeploymentSays` |
| A tenant's Slack secret | `server/core/frontdoor.go` | `TestASlackReferenceIsTheDeploymentsToWrite` |
| A connection going back to the claim it named people by before | `server/core/connection.go` | `TestAConnectionNamesItsPeopleByOneClaim` |

### At which port

| | held to it by |
| --- | --- |
| `server.addr`: walled and gated; the general writes (`Patch`, `Apply`) are closed, and each entity's own verbs are the writes there are | `TestUpdateIsTheNarrowWrite` |
| No port serves a general write, of any entity, and it is not a setting: a file that says `allow_general_writes` is refused at start | `TestNoGeneralWriteIsServed` · `TestAFileThatOpensGeneralWritesIsRefused` |
| A session is made by a sign-in alone: no RPC adds, changes or erases one, in any client, and the box only reads them. A link and a continuation have no RPC that changes one. An entity has an `Apply` only where a verb of roster's writes through it -- `Role` (`Narrow`), `Tenant` (`Close`, `Restore`) and `Connection` (a file's) -- and a tenant has no `Erase` | `TestNoRpcIsDeclaredThatNothingServesAndNothingCalls` |
| No server has a tenant's `Erase`, so no port serves it and the box offers no command for it: a tenant is closed, and a closed one is destroyed from a shell on the box. Asked at a port, it is a method nobody serves; typed at the box, the answer is that sentence; never the database's | `TestATenantIsNotErased` · `TestTheBoxOffersNoCommandThatErasesATenant` |
| No port answers a verifier -- a key's hash, a password's -- nor does a command at the box, in any format, nor the trail, nor the access record kept beside it, of a row read by one | `TestTheAdminListenerAnswersNoVerifier` · `TestTheBoxAnswersNoVerifier` · `TestNoVerifierReachesTheTrail` · `TestAKeyListCarriesNoVerifier` · `TestNothingDeclaredSecretReachesTheRecord` |
| Nor a badge's: `BadgeService/Add` and its general writes are shut, a badge is made by `Enrol`; no read and no command at the box holds its PIN or its verifier, and no line of the trail holds those or what it says | `TestABadgeAndItsPinOpenAStation` · `TestTheTrailOfABadgeKeepsNoPinAndNoVerifier` |
| No port takes a verifier from a caller either: a credential's general writes are shut by name, whatever `allow_general_writes` says, as a key's and a delegation's are -- the port that manages the deployment's own keys included | `TestAGeneralWriteDoesNotOpenACredentialsRow` · `TestAGeneralWriteDoesNotOpenAKeysRow` |
| No port takes a verifier as a name either: a request that names a key or a delegation by its `secret` arm, anywhere in it, is refused `InvalidArgument` before anything is read; roster finds a row by one in process, as it did | `TestAVerifierNamesNoRowOverTheWire` |
| No port lists a service that answers nothing: a service is registered for what it answers, and `OutboxService` answers nothing | `TestNoServiceIsRegisteredWithNoMethod` |
| What a port answers of what it does not do is so where it is asked: a nomination at `control.addr` is said to be read on the data plane, `MeService/Get` says a deployment's key is nobody of a tenant until it names one, and a tenant's `Erase` is one sentence, what does end a tenant, at every port | `TestWhatTheOperatorsPortsAnswerIsSo` |
| No port takes a moment the server stamps, of any entity: when a row was made, when somebody was suspended, when their sign-ins were ended. A write made in process -- the deployment's own, at start or from a shell on the box -- may say one | `TestNobodyAtAPortSaysWhenARowWasMade` · `TestAnOperatorSaysNoMomentEither` |
| A store that could not be asked is not said to whoever asks: a key, a delegation or a key narrowed by `roster-at` the store could not look up is `Unavailable` in roster's words, whoever sent it, and what the store said is on the log at `ERROR` | `TestTheStoresWordsAreNotSaidToWhoeverAsks` |
| A caller who left is no fault of roster's: a call whose caller hung up while its credential or its row was read is `Canceled` on every road -- a key, a delegation, a key narrowed by `roster-at` -- and from a handler's read, whatever the database said of it, and leaves no line at `ERROR`; one whose deadline passed is `DeadlineExceeded` and keeps the line naming the store; with the caller still there, a store that cannot be asked is `Unavailable` with the line, as above | `TestACallerWhoLeftIsNoFaultOfTheStore` · `TestACallerWhoLeftMidReadIsCanceled` |
| A reference whose identifier does not read is the caller's mistake, `InvalidArgument`, in the words of every generated read (`id: got 3 bytes, want 16`), at every port | `TestAnIdentifierThatDoesNotReadIsInvalidArgument` |
| `control.addr`: a key calls what its holder is bound on the control plane | `TestAKeyAtTheControlListenerIsWhoseItIs` |
| `admin.addr`: no wall, and the rule about whose way in is written is not asked. It is the deployment's root, and said to be ([operating.md](../operating.md)) | `TestAnOperatorAdministersCustomers` |
| `admin.addr` writes as one what the data plane writes as one: a tenant, a directory's person, an address that moves from one person to another -- and two operators asking at once do not take somebody's last two ways in | `TestATenantMadeAtTheOperatorsPortIsWholeOrNotThere` · `TestTheOperatorsStackWritesAsOneWhatTheDataPlaneDoes` |
| What needs no credential is named one method at a time, and a password is not checked for nobody | `TestNobodyVerifiesAPasswordAnonymously` · `TestIntrospectIsNotPublic` |
| `TokenService/Introspect` says one thing of every token it will not vouch for -- never minted, revoked, expired, its holder suspended or erased, a delegation another app was given: `NotFound`, *no such token*, the door's words | `TestIntrospectSaysOneThingOfATokenThatIsNone` |
| A session is minted when nothing is left to prove: roster's own sign-in asks somebody's second factor, on both planes | `TestRostersOwnSignInAsksTheSecondFactor` |
| The two planes are two databases: a deployment that names one for both is refused, so that a customer's session is never an operator's | `TestTwoPlanesAreTwoDatabases` |
| The LDAP directory's port, before a bind: the root DSE is read and nothing else is -- a search is *bind first*, WhoAmI names nobody, and the writes, compare and password modify are refused as they are to everybody -- and the root DSE lists StartTLS only where a StartTLS on that connection would be taken | `TestBeforeABindIsWhatTheManualSays` · `TestTheRootDseListsStartTlsOnlyWhereItIsOffered` · `TestLdapServeSaysStartTlsWhereItWasGivenACertificate` |

### At the box

Not a call's: what an operator at a shell on the box may rely on of the
commands themselves ([cli.md](cli.md)).

| | written in | held to it by |
| --- | --- | --- |
| What a command mints is the one thing on standard output, and what is said of it is on standard error: a key, a password `init` or `vouch reset` made, the key `sign-in` was handed. A password given with `--password-stdin` is printed nowhere | `cli/init.go` · `cli/signin.go` · `cli/key.go` · `cli/vouch.go` | `TestAMintedSecretIsAloneOnStandardOutput` |
| Where a command reads a list of methods -- `--allow`, `--serves` -- each is a method or a pattern in the form the gate matches by, `/<package>.<Service>/<Method>` with `*` for a whole part, and a word that could match nothing is refused before anything is opened, naming the flag and the word | `cmd/holder.go` | `TestAWordThatIsNoMethodIsRefused` |
| A command alters a plane's tables only where its `migrate` switch says this process may -- `control key add` as `login provision` -- and `init` alone makes both whatever the switches say, as the step a deployment runs first. `key add` refuses where there is no control plane to read the key, as `init` does | `cli/control.go` · `cli/key.go` | `TestControlKeyAddAsksBeforeItAltersTables` · `TestKeyAddRefusesWhereNothingReadsKeys` |
| `resources apply`, and its dry run, at a deployment whose database neither `init` nor `serve` has made, refuses before a row is read or written, naming the plane and what makes it, and makes no table, exit 1 | `cli/resources.go` | `TestResourcesApplyAtADatabaseNeverMadeSaysSo` |
| A group of commands typed with nothing after it says a subcommand is required, and fails; and no command or flag is offered that works in neither mode -- the trail's `add`, a close or a restore of the control plane's tenant, `vouch enrol --tenant` and `--address`, and under `control` the five that ask who is calling (`consent agree\|withdraw\|settled`, `email claim\|confirm`) | `cli/` | `TestAGroupWithNothingAfterItFails` · `TestNoCommandIsOfferedThatWorksNowhere` |
| An entity command given an `-o` or an `--in` that is none of theirs is refused before anything is opened: nothing is written and then reported as failed | `cli/entity.go` | `TestAWrongFormatIsRefusedBeforeTheWrite` |
| `tenant add` names its tenant, by NAME or an alias in REQ, or is refused: a tenant is not erased, so one made under an alias nobody chose is not taken back by a command | `cli/entity.go` | `TestATenantIsNotAddedUnderAnAliasNobodyChose` |
| `forget`, `restore` and `hold` given an identifier the customers' database does not have say so, and do nothing; an operator's is the control plane's, which they do not read | `cli/forget.go` | `TestAnIdentifierNobodyHasIsSaidToBeNobodys` |
| `version --short` prints the commit the binary was built from, in an image as at a desk: an image's build hands it in, having no `.git/` for the toolchain to read | `cli/version.go` · `Dockerfile` | `TestAnImageSaysWhichCommitItIs` |
| A process's exit status says which kind of failure it was: `2` an invocation refused by reading the command line alone, `3` a check that ran to its end and found what it looks for -- `trail verify`, `trail rows`, `login doctor`, `vouch verify` answered anything but *yes*, and `control vouch prove` answered *no*, and no other command -- and `1` everything else; what is printed is the same whichever | `cli/status.go` · `cmd/roster/main.go` | `TestAnExitStatusSaysWhichKindOfFailure` · `TestTheManualsListOfChecksIsTheCommandsThatExitThree` |

### At the box, of the trail

Not a call's: what an operator at a shell on the box may rely on of the
commands that move and destroy the trail ([operating.md](../operating.md) §
*The audit trail*).

| | written in | held to it by |
| --- | --- | --- |
| A dry run changes nothing, with a window of the operator's own or with none: `trail prune --dry-run` says what the policy's pass would take, and takes nothing | `cli/trail.go` | `TestADryRunOfThePolicysPassChangesNothing` |
| A flag the road taken does not read is refused by its name: `--kind`, `--archive` and `--discard` with no window. And what is refused of a discard is what was said twice, `--discard` beside `--archive`; alone it is taken whatever archive the deployment names, and leaves what a legal hold is on | `cli/trail.go` | `TestAFlagThePolicysPassDoesNotReadIsRefusedByName` · `TestADiscardByHandIsTakenBesideAnArchive` |
| A window of nothing is everything, and is refused in both spellings: `--older-than 0`, and a `--before` that has not come yet | `cli/trail.go` | `TestAWindowThatEndsInTimeToComeIsRefused` |
| Work that logs rather than fails is said, on stderr, and what it could not do fails the command: the policy's pass (`trail prune`), and the payment of the archive's half of an erasure (`forget`). The person is still forgotten where the transaction reached, and what is left is owed | `cli/telemetry.go` | `TestAPassAtTheBoxSaysWhatItDidAndFailsWhenItCouldNot` · `TestForgettingAtTheBoxSaysWhenTheArchivesHalfIsStillOwed` |
| What an act on the archive passed over is said too -- a chunk the account does not have, left alone by a purge or left out of a check of the rows -- and is no failure of that command's: `trail verify` fails for it | `cli/trail.go` | `TestAnActOnTheArchiveSaysWhatItLeftAlone` |
| An acceptance of rows says who and why: who is the operator `--as` names, checked as it is everywhere, or the shell alone; each line it writes names that operator; the why is said on stderr and is not on the trail | `cli/trail.go` | `TestAnAcceptanceOfRowsSaysWhoAndWhy` |
| `trail owed` names a hold as keeping an erasure only while the tenant is held | `cli/trail.go` | `TestWhatTheTrailOwesSaysWhetherTheHoldIsStillThere` |
| What the two checks do **not** find is said, and the page is held to the checks. `trail rows` holds each row to the newest line about it, by that line's identifier, moment and action: a line's actor, tenant or patch rewritten, any other line rewritten or removed, a line added in the past and a write undone with its line are found by neither check. Neither reads the control plane or the access record, and a pass that could not write its archive leaves `unkept`, which only an acceptance clears | [operating.md](../operating.md) § *The audit trail* | `TestWhatNeitherCheckOfTheTrailFinds` · `TestNeitherCheckReadsTheControlPlaneOrTheAccessRecord` · `TestAPassThatCouldNotWriteItsArchiveLeavesACheckpointTheStoreNeverKept` |

And of the `audit:` block a deployment starts from, which is not a setting a
call is decided by: what is refused of it, where the process comes up.

| | written in | held to it by |
| --- | --- | --- |
| An `audit:` block that cannot be meant is refused at start, in a sentence that names the key. Two things that cannot both be meant: a discard beside a digest key, `destroy` with no `retain`, a `store:` witness inside the archive. And what nothing reads: `discard` with no `retain`, a kind's block that says nothing, `every` with no window, `hear_within` with no witness, a time that is less than none | `cmd/config.go` | `TestAnAuditBlockThatCannotBeMeantIsRefusedAtStart` |
| Which kinds a block may be written for, and whose discard a digest key refuses, follow from what the trail holds lines about, and not from a list: the trail's own tables take no block, and the access record's discard is taken | `cmd/config.go` | `TestWhatAKindsBlockMaySayFollowsFromWhatTheTrailHoldsOfIt` |
| A kind's block that says its content and no window keeps the deployment's window, and `profile: forever` is how a block says for ever | `cmd/config.go` | `TestAKindsContentAloneKeepsTheDeploymentsWindow` |
| What looked as if nothing read it, and is read, still starts: a checkpoints key with no archive, a floor, `every` where a witness waits on it. And every `audit:` block the pages show, and every file and environment this repository ships | `cmd/config.go` | `TestWhatOfAnAuditBlockIsReadAfterAllStillStarts` · `TestEveryAuditBlockThePagesShowStarts` |

And of the rest of that file, refused before anything is opened, in a sentence
that names the key as the file writes it (`cmd.Config.Meant`).

| | written in | held to it by |
| --- | --- | --- |
| A listener block's `tls:` is its gRPC listener's alone, and the `http.addr` beside it is plain: a block whose certificate is asked of every caller has no plain port beside it, and one whose certificate is not is said at start | `cmd/config.go` | `TestABlockThatAsksForACertificateHasNoPlainPortBesideIt` · `TestTlsBesideAnHttpPortIsSaidAtStart` |
| A key nothing reads is refused by name, payday's among them: `allow_reflection` on any of the three listeners, since no port serves reflection, `db.dev_dsn` or `control.db.dev_dsn`, since roster plans no migration, and `watch.namespace` or `control.watch.namespace`, since no broker roster links reads it | `cmd/serve.go` | `TestAKeyNothingReadsIsRefusedByName` |
| A database named by nothing is refused, each plane's by its own key: an empty `db.dsn`, and an empty `control.db.dsn` where `control.db.driver` is said. A command at the box on a configuration that names no `db.driver` says that it reads the deployment's database and which commands ask a running roster instead | `cmd/serve.go` · `cli/cli.go` | `TestADatabaseNamedByNothingIsRefused` · `TestACommandOfTheBoxSaysSoWhereNoDatabaseIsNamed` |
| An `http` listener that would answer nothing it is there for is refused: a `control.http.addr` with neither `allow_web` nor `allow_pprof`, and an `admin.http.addr` or `server.http.addr` that serves a console with no `allow_web`. Every file this repository ships and every block its pages show is held to what is refused here | `cmd/config.go` | `TestAPortThatWouldAnswerNothingIsRefused` · `TestTheFilesADeploymentStartsFromAreMeant` |
| A secret is not said back: a `vouch.keys` value or a `--tenant-key` that cannot be read is refused in a sentence that says the form and not the value; `roster config` prints no value of `login.hydra.header` | `server/vouch` · `cli/account.go` · `cmd/consumers.go` | `TestAKeyWrittenWithoutItsNameIsNotSaidBack` · `TestWhatRosterConfigPrintsHoldsNoSecret` |
| A duration or a count less than none is refused, by its key, wherever the file holds one -- found by walking the configuration, so that one added is held too. `server.timeout` and its like are left: payday reads less than none as no deadline at all | `cmd/config.go` | `TestAClockLessThanNoneIsRefused` |
| What has a form is held to it at start, by its key: `host.resolver` is empty, `none` or an address with its port; `login.hydra.admin`, `login.base` and `account.base` are URLs of `http` or `https` with a host and no credential before it, which is not said back; a page's directory, where one is said, is there; an origin is a scheme and a host; no two `vouch.keys` share a name, which is said and neither value; an `ldap.bases` value is a suffix | `cmd/config.go` · `cmd/consumers.go` | `TestWhatHasAFormIsHeldToItAtStart` · `TestAnAddressCarriesNoCredential` |
| What is written down and cannot take effect is refused, naming both keys: `admin.console.dir` with no control plane or no `admin.http.addr`; `server.console.dir` with sign-in on and no `server.http.addr`; `limit.burst` with no `limit.rate`, on any of the three listeners; `policy.refresh` with no `policy.file`; `watch.dsn` or `control.watch.dsn` under a broker that reads none. A consumer's block with no address still starts, and so does a listener's `http.allow_web` or `http.origins` with no `http.addr`, which says nothing and does nothing: a listener is switched off by its address alone | `cmd/config.go` | `TestWhatCannotTakeEffectIsRefused` · `TestAListenerSwitchedOffIsNotRefusedForWhatItWouldHaveAllowed` |
| A lease of several processes over a plane whose database is SQLite is refused, naming the plane's `db.driver` and `spin.lease`. A control plane's broker refusing its database says where it was taken from, where `control.watch.broker` is unsaid | `cmd/config.go` · `cmd/serve.go` | `TestALeaseOfSeveralOverSqliteIsRefused` · `TestTheControlPlanesTakenBrokerIsSaidWhereItIsRefused` |
| A listener block's certificate is read before anything is opened, by its key: `cert` and `key` both or neither, and each, and `client_ca`, a value that can be read | `cmd/config.go` | `TestACertificateThatCannotBeReadIsRefusedBeforeAnythingIsOpened` |
| A value kept somewhere else is written as the loader writes it, `${file:/path}` or `${env:NAME}`, a tenant key in the map and a seal in the list as well: an app's keys and seals, and `account.mail`'s username and password. Written `file:/path` or `env:NAME`, it is refused at start, saying how to write one; a key written as itself is taken, and `roster config` prints it as `<redacted>` | `cmd/consumers.go` | `TestAValueKeptSomewhereElseIsWrittenAsTheLoaderWritesIt` |
| A command's credential is one key, `client.auth.credential`, the key itself or where it is kept, `${file:/path}` for a mounted secret, and one named and not there is refused rather than a call as nobody; `client.auth.credential_file` is a key nothing reads | `cmd/config.go` | `TestACommandsCredentialFromAFileIsAReference` |
| An app fronts its tenants one way: a deployment key beside tenant keys -- from the file, `--tenant-key` or the environment -- is refused at start, naming both keys as the file writes them and both flags | `cli/account.go` | `TestBothKindsOfKeyAreRefusedInTheFilesWords` |
| The directory's certificate is a value of the file, `${file:/path}`, `${env:NAME}` or the PEM itself, and `--tls cert.pem,key.pem` names two files. Half a pair is refused naming both keys; a pair that does not match, or a value with no certificate in it, naming the key and never what it holds; `roster config` shows `ldap.tls.cert` and leaves `ldap.tls.key` out | `cli/ldap.go` | `TestADirectorysCertificateIsRefusedByItsKeys` · `TestLdapServeSaysStartTlsWhereItWasGivenACertificate` |

### Of a release

Not a call's: what an operator deploying a release may rely on of the image it
names ([README](../../README.md#what-the-image-is-made-of)).

| | written in | held to it by |
| --- | --- | --- |
| A release's image is the build `main` pushed for the tagged commit, by its digest, and no other: nothing is built for a tag, and the one write is the tag's own name. A tag of a commit with none fails and names nothing. A release's name does not move: where the registry has it at another digest the run fails and writes nothing | `.github/workflows/release.yml` | `TestATagNamesTheImageMainPushedAndBuildsNothing` |

## What roster does by itself

Not refusals. These are rows roster writes beside the one a caller asked for,
each because the row alone would have been unfinished. They are opinions in
the plainest sense: nobody configured them, and they are undone by the same
writes anybody would use.

| | written in | held to it by |
| --- | --- | --- |
| A deployment's first operator is bound every method, on the control plane | `cmd/init.go` | `TestInitSeedsAnOperator` |
| `roster init` says the customers there are: none, and that the admin console makes the first; or how many, which a file declared and which were made before it | `cli/init.go` | `TestInitSaysTheCustomersThatAreThere` |
| A tenant is made with `admin` in it, a role `everything` that holds every method and is bound to them, and a role `self-service` that nobody is bound | `server/core/tenant.go` | `TestATenantIsMadeWithSomebodyWhoCanAdministerIt` · `TestWhatSomebodyDoesToTheirOwnAccountNeedsNoRole` |
| **Whoever makes a group manages it**: somebody of the tenant who makes a group is put in it, holding the tenant's `group-manager` role there. A group the deployment makes has no manager | `server/core/group.go` | `TestWhoeverMakesAGroupManagesIt` |
| The tenant's `group-manager` role is made the first time a group needs it, and one that is there already is used as it stands -- or refused, where it names what a manager may not hold | `server/core/group.go` | `TestATenantsOwnManagersRoleIsTheOneAMakerHolds` |
| A directory's `Provision` makes the person, their identity and their address in one write, or none of them | `server/core/directory.go` | `TestADirectoryMakesPeopleAndOnlyNewOnes` |
| A rule that counts other rows under two callers at once takes a write on a row both of them name -- the person's, the tenant's, the site's -- and that write changes nothing of the row: it is as the trail keeps it, and `roster trail rows` finds nothing in it | `cmd/policy.go` | `TestALockLeavesItsRowAsTheTrailKeepsIt` |
| A session at roster's own door is on the trail of the plane it is a row of: made by a sign-in, its idle clock moved, ended by a sign-out -- each by whoever it is of, under their tenant -- and collected by the sweep. A line says which session and when, and nothing of the cookie; and `roster trail rows` finds nothing in one | `server/session` | `TestASessionMadeAtRostersOwnDoorIsOnTheTrail` · `TestAnOperatorsSessionIsOnTheControlPlanesTrail` |
| A line of the trail that says a row went -- collected by a sweep, taken with somebody forgotten or with a tenant destroyed, a consent past its keep -- is filed under the tenant the row was of: that tenant reads it, and a hold on the tenant keeps it beside the lines that say the row was there | `server/expire` | `TestWhatASweepCollectsIsSaidUnderTheTenantItWasOf` · `TestWhatGoesWithAPersonOrATenantIsSaidUnderThatTenant` · `TestAHoldKeepsTheLineThatSaysARowWent` |
| A time roster stores is at the microsecond on every database, as PostgreSQL keeps it: what it writes itself past the generated store -- a session, a person forgotten or restored, a tenant destroyed, a name released -- as what the store writes. What roster answers after a write is what a read of the row gives: a session's times, a link's end, a lockout's end, when somebody left. A row stored before, with nanoseconds on SQLite, is read, moved and found by every comparison as it was, and nothing is migrated | `internal/moment` · `server/session` · `server/forget` · `cmd/policy.go` · `server/vouch` · `server/me` | `TestASessionsTimesAreWhatTheDatabaseKeeps` · `TestASessionStoredBeforeIsReadAsItWas` · `TestSomebodyErasedBeforeIsDueAsTheyWere` · `TestAPersonLeavesWhereTheirTenantOffersIt` · `TestALinkIsAWayInThatSomebodyElseDelivers` |
| A decision an operator makes at the admin port is recorded with when it was made: the control plane's row for a write, written before the write is attempted, carries the call's own moment, no later than anything the write then records in the data plane. A row written before this has none (the column was left empty: read back as the year one, and sorted apart from the rest of that trail); its identifier still says when, to the millisecond, being a UUIDv7, and nothing rewrites it | `cmd/admin.go` (`Intent`) | `TestEveryOperatorWriteLeavesBothTrails` |
| A sweep says a row went once: a line is recorded for a row the pass's own delete removed and for no other, so two passes at once -- around a failover -- say each row once between them | `server/expire` | `TestTwoSweepsAtOnceSayEachRowWentOnce` · `TestAPassSaysOnlyTheRowsItsOwnDeleteRemoved` |
| When a key was last used is a line of its own, `roster.apikey.use`, by nobody and at most once an hour for a key: no line about a key is under the verb of the call the key was presented for | `server/keys/keys.go` | `TestAKeysLastUseIsALineOfItsOwn` |
| What a command at the box writes is called on the trail what the same act is called over the wire, on every line of it -- a reset `CredentialService/Issue`, a key minted `ApiKeyService/Issue` -- and an act with no RPC a name of roster's own: `roster.hold.place`, `roster.hold.lift`, `roster.alias.free` | `cli/entity.go` · `cli/hold.go` · `cli/forget.go` | `TestWhatTheBoxDoesIsCalledWhatTheWireCallsIt` |
| And a tenant's alias freed by the sweep once its hold is over is `roster.alias.free` too: one act, one name, wherever the alias is freed | `server/forget/tenant.go` | `TestAnAliasFreedByTheSweepIsCalledWhatTheCommandCallsIt` |
| A line of the trail with no RPC is named by one of seventeen names of roster's own, each in one table of [operating.md](../operating.md) with the act that writes it and the row the line is about | `server/` · `cli/` · `cmd/policy.go` | `TestTheTrailsOwnNamesAreTheManualsTable` |
| A call that showed, wrote or was refused somebody's personal data is a row of the access record, **under the tenant of whoever it was about**: what an operator or a deployment key read of a customer's person is the customer's, whether they read the row whole or two fields of it; a refused call is under the tenant of the row it named by identifier, another tenant's across the wall included, and under the caller's where it named nothing that exists. A hold on that tenant keeps them | `cmd/record.go` | `TestWhoReadOrWroteWhoseDataIsRecorded` · `TestAReadIsFiledUnderTheTenantOfWhoeverWasRead` · `TestAKeysReadIsFiledUnderTheTenantOfWhoeverWasRead` · `TestAReadAtTheBoxIsFiledUnderTheTenantOfWhoeverWasRead` · `TestARefusedReadAcrossTheWallIsOnTheRecordOfWhoseRowItNamed` · `TestAHoldKeepsAReadThatLeftTheTenantOut` |
| What `roster scim adopt` writes -- each account at the connection, and what it takes away of what the directory said -- is a row of it naming the operator at the shell, as the same write through `roster --as … identity add` is | `cli/scim.go` | `TestAdoptsLinksAreOnTheRecordUnderWhoeverMadeThem` |
| A name given with `--as` is looked up by every command at the box that opens the database, and one that is nobody's, or somebody's who is stopped, is refused before anything is written -- and any name before `roster init` has made the control plane's tables, in those words. A command that writes somebody's way in or their standing -- `key add`, `key revoke`, `control key add`, `vouch reset\|set\|unlock` on either plane, `control vouch enrol\|prove`, `restore` of a person -- keeps it: its write leaves the row the same write through `roster --as … <entity> <verb>` leaves, naming them, and no read's | `cli/cli.go` · `cli/entity.go` | `TestANameGivenAtTheBoxIsLookedUpWhereverItIsGiven` · `TestAWayInWrittenAtTheBoxIsOnTheRecordUnderWhoeverWasNamed` · `TestEveryCommandAtTheBoxSaysWhetherItKeepsWhoIsNamed` · `TestANameGivenBeforeAnybodyExistsIsRefusedInWords` |
| A command at the box that writes somebody's way in -- `key add`, `key revoke`, `control key add`, `vouch reset\|set\|unlock` on either plane, `control vouch enrol\|prove`, `restore` of a person or a tenant -- is refused without `--as` where the deployment has a control plane, as an entity command is: before it opens anything, with status 2, and nothing written; given it, the write is on the access record under who it names | `cli/entity.go` · `cli/key.go` · `cli/vouch.go` · `cli/control.go` · `cli/forget.go` | `TestALocalWriteOfSomebodysWayInNamesWhoRanIt` · `TestTheManualsListOfCommandsThatNeedAsIsTheCode` |
| How somebody signs in, read by an administrator or an operator (`HolderService/SignsIn`), is a row of it naming the person and each account at a provider it answered. What somebody is told of themselves (`MeService/Get`), by themselves or through an app they are using, is **not**: it takes no subject, and is nobody reading somebody else's data. An answer that carries a personal field's name in a message of its own is named in a test with which of the two it is | `server/core/holder.go` · `server/me` | `TestReadingHowSomebodySignsInIsOnTheRecord` · `TestWhatSomebodyIsToldOfThemselvesLeavesNoRow` · `TestEveryAnswerThatNamesSomebodyIsOnTheRecordOrSaysWhy` |
| A badge that opened a station is a row of it, a read under the tenant of whoever it opened for, naming the station and the badge. A code nobody has leaves none, and a wrong PIN reads nobody | `server/core/badge.go` | `TestAVerificationThatAnsweredIsOnTheAccessRecord` |
| A row of it keeps how a read was asked and none of the words it was asked by: identifiers, what was selected and a page's size stay; an alias, a name, an address, a subject, a number, a fragment, a cursor and a secret do not, whatever RPC it was. So nothing declared `secret` reaches it, and what is left of somebody forgotten is identifiers | `cmd/record.go` | `TestARowKeepsHowItWasAskedAndNotTheWordsItWasAskedBy` · `TestNoWordOfAnyRequestIsKept` · `TestNothingDeclaredSecretReachesTheRecord` · `TestASecretThatLooksLikeAnIdentifierIsNotKept` · `TestWhatIsLeftOfSomebodyForgottenOnTheRecordIsIdentifiers` |
| What its writer writes in one go is written whole or not at all, so a flush that failed part way and is tried again writes each read once | `cmd/record.go` | `TestAFlushThatFailsPartWayWritesNothing` |

## What a tenant or a deployment switches

Where a call is decided by something somebody set. A tenant's are rows of the
tenant, written by whoever holds the write across it; a deployment's are its
configuration.

| | set by | where | held to it by |
| --- | --- | --- | --- |
| What somebody does to their own account: any of it, or none | the tenant | the methods of its `self-service` role | `TestWhatSomebodyDoesToTheirOwnAccountNeedsNoRole` |
| What a group's manager may do to their group | the tenant | the methods of its `group-manager` role | `TestATenantsOwnManagersRoleIsTheOneAMakerHolds` |
| Whether somebody may delete their own account. Somebody a directory provisions does not, whatever it says | the tenant | `config.leave` | `TestAPersonLeavesWhereTheirTenantOffersIt` · `TestSomebodyTheirDirectoryProvisionsDoesNotLeaveOnTheirOwn` |
| Whether a password is a way in | the tenant | `config.password` | `TestATenantSaysWhetherAPasswordIsAWayIn` |
| Whether somebody arriving through a provider for the first time is made, or refused: `invited`, `expected`, `domains` or `enrolling`, each admitting whoever the one before it does. A front door at `domains` or `enrolling` holds `HolderService/Add`, and one at either of the other two does not | the deployment | a front door's `enrol` | `TestAStrangerIsRefusedUnlessTheDeploymentEnrols` · `TestAStrangerIsEnrolledWhereTheDeploymentSaysSo` · `TestTheProvisionedRoleAllowsWhatThePolicyAsksFor` |
| And narrower, for one tenant: what applies is the narrower of the front door's `enrol` and the tenant's, and a tenant that says nothing gets the front door's. A tenant never widens it: one at `enrolling` under a front door at `expected` makes nobody. Read at the sign-in of somebody nobody has linked, so a change is the next such sign-in's | the tenant | `config.enrol` | `TestATenantNarrowsItsFrontDoorAndNeverWidensIt` · `TestATenantSaysWhoTheAccountAppMakesAPersonOf` |
| Under `domains`, a stranger is made only where the provider says their address is verified, its domain (the exact string after the last `@`) is a mail domain of the tenant, and that mail domain's `provider` is the connection they arrived through; anybody else is `403`, *this account has not been invited*, and nobody is made. Another provider's *verified* about an address at the tenant's domain makes nobody. Somebody the tenant entered is admitted first, at an address anywhere and through any connection that verified it, as under `expected` | the tenant | `config.enrol` · `MailDomain.provider` | `TestATenantAtDomainsMakesWhomItsOwnDirectoryVouchesFor` · `TestSomebodyEnteredArrivesUnderDomainsThroughAnyConnection` |
| `config.enrol` is one of the four, or unset: a number that is none is refused, `InvalidArgument`. From a file it is one of the four words, and a file that does not mention it leaves it as it is; a file that says it makes it the file's at a port. And a file applied, or a console's form saved, carries every setting of `config` it does not say as the row has it | the tenant | `config.enrol` | `TestATenantsEnrolIsOneOfTheLevels` · `TestAFileSaysWhoATenantEnrols` · `TestASettingAFileDoesNotMentionSurvivesItsApply` |
| A mail domain routes to a connection of its tenant, by name, or to none: a `provider` that is no connection of the tenant is refused, `NotFound`, *provider: Connection not found*, by `MailDomainService/Add` and `/Update` and from a file. A connection a mail domain of its tenant routes to is not erased: `FailedPrecondition`, *… is still named by another row and cannot be erased*, naming the domain. A row written before this that names no connection is not looked at again, routes nowhere, and under `domains` admits nobody of its domain | the tenant | `MailDomain.provider` | `TestAMailDomainRoutesToAConnectionOfItsTenantOrToNone` |
| Whether a terminal is signed in from a browser | the deployment | `account.terminal` | `TestADeploymentThatDoesNotSignTerminalsInSaysSo` |
| Whether the issuer's consent hop draws a screen. A device's flow is drawn one, whatever it says | the deployment | `login.consent` | `TestTheConsentScreenIsDrawnWhenTheDeploymentAsksForOne` · `TestADeviceIsGrantedOnAScreen` |
| How many digits a badge's PIN is, at least four and at most twelve, and how many wrong PINs lock a badge and for how long: five, until somebody unlocks it, unless said. A `min_length` under four or over twelve is refused at start | the deployment | `vouch.badge` | `TestAPinIsDecimalDigitsOfTheDeploymentsLength` · `TestTheFifthWrongPinLocksABadgeUntilSomebodyUnlocksIt` · `TestABadgeLockGivenATimeLiftsByItself` |
| Whether badges are held at all: a PIN is sealed under the deployment's keyring, so with no `vouch.keys` every verb of `BadgeService` that holds or checks one is `Unimplemented`; a keyring rolled forward still opens what an older key sealed | the deployment | `vouch.keys` | `TestADeploymentWithNoKeyringHoldsNoBadge` · `TestAPinIsSealedAndARotatedKeyringStillOpensIt` |
| How many wrong secrets lock an account, and for how long. A guess at an account that is locked is not counted, so it does not push the lock out | the deployment | `vouch.lockout` | `TestTheLockoutIsTheDeploymentsNumbers`, `TestTheConsolesSignInCountsByTheDeploymentsLockout` · `TestTypingAtALockedAccountDoesNotPushTheLockOut` |
| A password in a corpus of leaked ones is refused, `FailedPrecondition`, by every road that writes one, a reset's generated one included | the deployment | `vouch.breached` | `TestASecretSomebodyHasLostIsRefused` |
| How long a stream left open goes before whoever opened it is asked again | the deployment | `stream.recheck` | `TestAStreamLeftOpenIsAskedAgainWhoOpenedIt` |
| How long a row of the access record is kept: for good until a window is named, which `serve` says as it starts for as long as none is and nobody said for good is meant. A window of its own needs no archive | the deployment | `audit.by.access` | `TestServeSaysWhenTheAccessRecordHasNoWindow` · `TestAWindowOfItsOwnBoundsTheAccessRecordWithNoArchive` |
| How often the data plane asks an idle connection whether it is there, how long it waits, and how often a client may ask: every minute, twenty seconds and every twenty seconds where nothing is said, so a follower that asks every thirty is not hung up on. A connection's age ends no stream that is open unless its grace is said beside it, which `serve` says as it starts | the deployment | `server.keepalive` | `TestWhereNothingIsSaidOfKeepaliveAFollowerMayAsk` · `TestAnAgeWithNoGraceIsSaidAtStart` |
| Whether a follower hears every process or only the one it is connected to: `memory` beside a lease of several processes, on either plane, is said once as `serve` starts, and refused nowhere | the deployment | `watch.broker` · `control.watch.broker` · `spin.lease` | `TestABrokerOfOneProcessBesideALeaseOfSeveralIsSaidAtStart` · `TestTheLineAboutABrokerOfOneProcessAsksBothPlanes` |
| Whether a front door's cookies go without `Secure`: only beside an `http` base. Beside an `https` one the switch is refused at start, naming both keys, for the account app and the Login App | the deployment | `account.insecure_cookie` · `account.base` · `login.insecure_cookie` · `login.base` | `TestACookieWithoutSecureBesideAnHttpsBaseIsRefused` |
| Where the trail goes as it leaves the database: a directory on a path, beside a lease of several processes, is said once as `serve` starts -- each has to be one every process mounts -- and refused nowhere | the deployment | `audit.archive` · `audit.checkpoints.dir` · `audit.checkpoints.witnesses` · `spin.lease` | `TestAnArchiveOnADiskIsSaidWhereThereMayBeSeveralProcesses` |
| Whether two processes on one database are one deployment: with `postgres` for both, a follower of the sync stream at one hears a write made at the other, an operator's session made at one admin listener is answered at the other, and each loop runs in one of them and is taken by the other once that one stops | the deployment | `watch.broker` · `spin.lease` | `TestTwoProcessesOnOneDatabase` · `TestAConsoleWatchingOneReplicaHearsTheOther` |
| What somebody holds beyond their rows | the deployment | a file ([file-policy.md](file-policy.md)) | `TestFilePolicyJoinsEveryPermissionReader` |
| Which writes a hook the deployment names is asked about, and that it can only refuse: a write a pattern covers is asked about before it commits, once a row it writes and under the method its caller called; a refusal writes nothing and is on the access record by its code, its words on the log; a hook that does not answer in `hook.timeout` -- two seconds unless said, never past the caller's deadline -- that nobody listens for, or that answers an error writes nothing either, and never goes on; a write no pattern covers asks nobody. An app that runs roster in its own process hands the same in Go (`cmd.Config.Admission`) and its answers are told a caller in the same words | the deployment | `hook.addr` · `hook.writes` · `hook.timeout` · `hook.insecure` · `hook.ca` · `hook.ways_in` | `TestAHookThatRefusesLeavesNothingWritten` · `TestAHookThatDoesNotAnswerWritesNothing` · `TestAWriteNoPatternCoversAsksNobody` · `TestAVerbIsAskedAboutUnderItsOwnName` · `TestAPolicyInTheProcessIsAskedAsAServiceIs` |
| What a hook is told: the method, who is asking, how they arrived and for whom, the request, the row's entity, identifier and tenant, the row before and after and their labels -- and nothing a schema or roster calls a secret, and no credential of the caller's | the deployment | `hook.writes` | `TestAWriteAHookCoversIsReviewedWithWhatTheContractSays` · `TestNoSecretOfARequestOrARowReachesAHook` · `TestNoSecretOfARequestReachesAHook` |
| No hook is asked about a read, a way in where `hook.ways_in` is not said, the control plane's rows, what roster writes for itself, or a command at the box; so a hook that is down shuts nobody out. A pattern that covers no method roster serves, only reads, or such a way in is refused at start by its index, and so are writes with no address and an address with no writes; `/roster.*/*` is every write but reads and those ways in | the deployment | `hook.writes` · `hook.ways_in` | `TestASignInWithTheHookDownSucceeds` · `TestAHookThatCannotBeMeantIsRefusedAtStart` · `TestEveryWayInIsOneNoHookIsAskedAbout` · `TestEveryVerbIsAReadAWayInOrAWriteAHookIsAskedAbout` · `TestACommandAtTheBoxAsksNoHook` |
| A hook that is down holds up only what it is asked about: with payday's thirty-two writes waiting on it, a write no pattern covers and a sign-in, a wrong password's count among it, go through at once, a further write it is asked about is `ResourceExhausted` at once, and those waiting are `Unavailable` at its deadline. On PostgreSQL; SQLite takes one write at a time, so there a write waiting on its hook holds every other until it is answered or its deadline passes | the deployment | `hook.writes` · `hook.timeout` | `TestAHookThatNeverAnswersHoldsUpOnlyWhatItIsAskedAbout` |
| With no hook, nothing of one is installed: the servers are built as they were | the deployment | `hook.addr` | `TestNoHookBuildsTheStackItAlwaysWas` |
| A hook is dialled over TLS and verified against the authority `hook.ca` names, or the system's roots where none is; `hook.ca` beside `hook.insecure`, one that cannot be read and one that holds no certificate are refused at start by the key | the deployment | `hook.ca` · `hook.insecure` | `TestAHookBehindItsOwnAuthorityIsVerifiedByIt` · `TestAHookThatCannotBeMeantIsRefusedAtStart` |
| A way in -- how somebody gets in or stays in, a method a person or a front door calls to sign in, redeem a link, take a provider's word or mint a session, or to set their own way in, and the same method where an administrator calls it for somebody else -- is asked about only where `hook.ways_in: true` is said; without it a pattern naming one is refused at start, naming the key and that a hook that does not answer then shuts out everybody who signs in that way, the box being where it is put right | the deployment | `hook.writes` · `hook.ways_in` | `TestAWayInIsAskedAboutWhereTheFileSaysSo` |
| A write somebody makes about another person's way in and that nobody makes for themselves or at a sign-in, a badge given to somebody (`BadgeService/Enrol`), is asked about as any write is: a hook that refuses it or does not answer leaves nothing written, and everybody still signs in | the deployment | `hook.writes` | `TestAWriteAboutSomebodyElsesWayInIsAskedAboutAsAnyWriteIs` |
| Making a person is not a way in: a hook that covers `HolderService/Add` is asked about a person a first sign-in makes where a tenant enrols them, so while it is down nobody new is made, and everybody who exists still signs in | the deployment | `hook.writes` · `login.enrol` | `TestEveryWayInIsOneNoHookIsAskedAbout` |

## What is not a rule, on purpose

Each of these was looked at and left. They are where a deployment that wants
otherwise would say so. What some of them let through is told, with an
example each, in [wide-grants.md](wide-grants.md).

| | why |
| --- | --- |
| **Suspending somebody, lifting it, and signing them out everywhere ask no reach.** Somebody who may `Disable` suspends an account wider than their own | it stops them and makes nobody them; somebody on call has to be able to stop a compromised account (D26). The last administrator is still kept |
| **Renaming somebody** asks no reach | a name is not a way in |
| **`TenantService/Update` cannot take away a tenant's last label** | a map with nothing in it is absent on the wire; done at the box until a field says *none* |
| **Two people who hold the same reach each other**, and somebody who holds nothing is reached by anybody who holds the method where they are | the rule guards what somebody may do, and not who they are. It is why a role naming a person's verb, bound across the tenant, is for managing other people |
| **Leaving a group or a team by oneself** | not something somebody does to their own account; decided 2026-11-15 |
| **A key that names what is somebody's own to do** still asks for a binding | the rule about a key's methods reads bindings |
| **A key or a delegation that lists `ApiKeyService/Issue` mints up to what its holder holds**, and its own list is not asked | the list narrows what the credential *calls*; what it hands out is its holder's, as for `BindingService/Add`. It is how a terminal is signed in -- the account page's delegation mints the key `roster sign-in` asked for. A key that has to be narrow does not list `Issue` ([wide-grants.md](wide-grants.md) § *A key that mints keys*); `TestAKeyThatMintsKeysMintsWhatItsHolderHolds`. Decided 2026-11-16 |
| **A connection's writes ask nothing about who arrives through it.** Somebody who may `Add` or `Update` one decides who its people are, an administrator among them | whoever says where a tenant's people are asked who they are answers for them, in any system that asks somewhere else. It is held across the tenant, the deployment's secret is not a tenant's to send, and it is on the page of wide grants (`TestAPageIsToldWhatAGrantHandsOver`) |
| **A grant that hands over more than it reads as is said, and not refused.** `roster role add`, `role widen` and `binding add` print on standard error what [wide-grants.md](wide-grants.md) says of each grant they made, by the grant's own methods, and of a grant of all of roster one note saying so, after the row; a caller who may not ask is told so in one line; stdout is the row alone and the exit status the write's | a write does not wait to be told it was meant: the owner's decision, 2026-11-15 (#310). `TestATerminalSaysWhatARoleOrABindingHandsOver` · `TestAGrantOfAllOfRosterIsToldOnce` · `TestATerminalThatMayNotAskSaysSoAndTheWriteStands` · `TestAtTheBoxARoleSaysWhatItHandsOverOnEitherPlane` |
| **An identifier the caller chose on `Add`** is taken, and says whether it was free | decided 2026-11-15 |
| **A `Relation`** is written and erased by whoever the role lets | no rule reads one |
| **A second factor** is not a way in on its own | it is asked for after somebody has said who they are |

## What the list shows

Read for what a hook could carry instead, there are three sorts of row above.

**Safety, and staying.** Everything under *hands out*, *takes away*, *a way
in*, *locked out*, *by proof*, *another tenant*, *a file declares* and *gone*.
A deployment that could turn one off would have a way to become somebody, or
to lose the tenant. A hook only refuses, so it could not turn one off anyway;
that is the same sentence from the other side.

**Scope, and fixed.** The five places, and what is the tenant's as a whole.
They are opinions -- a site's administrator does not make a person; a team's
administrator adds the people of the team's site -- and they are the ones a
page is drawn against, which is why they are fixed before one is. Finer than
these is the hook's.

**Opinion written into roster, and worth a second look.** A hook cannot relax a
rule, nor undo a row roster wrote, so one of these that a reasonable deployment
would want otherwise has to come out of the code -- or become a switch above --
to be anybody's choice. Each is a row of the lists above:

| | what it costs somebody who wants otherwise | proposed |
| --- | --- | --- |
| A number is held to what an address is | a directory does not write the number of anybody who holds more than its key | decided; said here because it is the one a deployment cannot take back |
| A person has one account at a provider | somebody with two accounts at one provider links one | keep: the second is nearly always a link that found the wrong row, and the refusal says so |
| Whoever makes a group manages it (*What roster does by itself*) | a deployment that wants groups made for others to manage unmakes the maker's place | keep: it is a write and not a refusal, so a hook could not carry it either way |
| A team's administrator adds only the people of the team's site | a tenant with people of no site puts them in one first | keep: it is what a grant made in a site reaches, and not a rule of its own |
| A site makes and erases no people | a regional office that hires asks the tenant | keep, and to be said again if a tenant asks |
| Somebody's keys are read by them and by whoever holds `SignsIn` across the tenant | a site's helpdesk does not list a person's keys | keep: reads are not a hook's |

And one in the other direction -- things roster has no rule about that a
deployment is likely to want one for, and says in a hook ([operating.md](../operating.md)
§ *A hook a deployment refuses a write by*): suspending
somebody wider than oneself; a colleague reaching a colleague; which groups
their people may leave; who may take whom out of a group that grants at a
relying party.
