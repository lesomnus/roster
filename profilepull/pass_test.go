package profilepull

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr"
)

const fakeGithubToken = "synthetic-deployment-token"

// community is a tenant whose people are numbered, and the providers they are
// asked about at. Holders are listed two at a time.
type community struct {
	*testing.T
	tenant    *rstr.Tenant
	people    []int
	providers []*rstr.ProfileProvider
	rows      map[pair]*rstr.ProfileSource

	unread bool         // the directory answers a list this worker refuses
	nobody []int        // whom the provider has nothing for
	broken []int        // whom the provider answers nonsense about
	shut   string       // the host that answers every request with its limit, not in asked
	outage bool         // the provider answers 500
	allow  int          // requests left before the provider says its limit is reached
	asked  []int        // whom a request was sent about, in order
	sent   []credential // what each request carried
	looked int          // holders whose snapshots were read
}

type credential struct{ host, authorization string }

func newCommunity(t *testing.T, people int, kinds ...string) *community {
	c := &community{T: t, rows: map[pair]*rstr.ProfileSource{}, allow: 1000}
	c.tenant = rstr.Tenant_builder{Id: []byte("tenant"), Config: rstr.TenantConfig_builder{
		Profile: rstr.TenantProfile_builder{PersonalTypes: []string{"github", "slack"}}.Build(),
	}.Build()}.Build()
	for n := range people {
		c.people = append(c.people, n+1)
	}
	for _, kind := range kinds {
		spec := rstr.ProfileProviderSpec_builder{Kind: kind}
		if kind == "slack" {
			spec.SlackSecretRef = "env:WORK"
		}
		c.define(nil, spec.Build())
	}
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	http.DefaultTransport = transport(c.provide)
	return c
}

func (c *community) define(owner *rstr.Holder, spec *rstr.ProfileProviderSpec) *rstr.ProfileProvider {
	id := uuid.New()
	p := rstr.ProfileProvider_builder{Id: id[:], Tenant: c.tenant, Owner: owner, Spec: spec}.Build()
	c.providers = append(c.providers, p)
	return p
}

func (c *community) job() *Job {
	return &Job{Tenant: "acme", Secret: func(string) (string, error) { return "workspace-credential", nil }}
}

func (c *community) holder(n int) *rstr.Holder {
	return rstr.Holder_builder{Tenant: c.tenant, Id: []byte(strconv.Itoa(n))}.Build()
}

// has gives somebody a snapshot at every provider.
func (c *community) has(people ...int) {
	for _, n := range people {
		for _, p := range c.providers {
			if p.HasOwner() && string(p.GetOwner().GetId()) != strconv.Itoa(n) {
				continue
			}
			at, who := "github.com", strconv.Itoa(n)
			if p.GetSpec().GetKind() == "slack" {
				at, who = "T1", "U"+who
			}
			c.put(c.holder(n), p, at, who, []byte("anchor"), rstr.ProfileValues_builder{DisplayName: "Kim"}.Build())
		}
	}
}

func (c *community) put(h *rstr.Holder, p *rstr.ProfileProvider, workspace, subject string, anchor []byte, v *rstr.ProfileValues) *rstr.ProfileSource {
	row := rstr.ProfileSource_builder{
		Id: []byte(string(h.GetId()) + string(p.GetId())), TenantId: c.tenant.GetId(), Holder: h, Provider: p, DateUpdated: timestamppb.Now(),
		Workspace: workspace, Subject: subject, AnchorId: anchor, Values: v,
	}.Build()
	c.rows[pair{string(h.GetId()), string(p.GetId())}] = row
	return row
}

// pass runs one and answers whom it asked about.
func (c *community) pass(j *Job, allow int) ([]int, Report, error) {
	c.asked, c.allow = nil, allow
	report, err := j.Sync(c.Context(), directory{read: c.read})
	return c.asked, report, err
}

func (c *community) read(method string, in any) proto.Message {
	switch method {
	case rstr.TenantService_Get_FullMethodName:
		return c.tenant
	case rstr.ProfileProviderService_List_FullMethodName:
		return rstr.ProfileProviderListResponse_builder{Items: c.providers}.Build()
	case rstr.HolderService_List_FullMethodName:
		if c.unread {
			return rstr.HolderListResponse_builder{Items: []*rstr.Holder{{}}}.Build()
		}
		from, _ := strconv.Atoi(in.(*rstr.HolderListRequest).GetAfter())
		to := min(from+2, len(c.people))
		res := rstr.HolderListResponse_builder{}
		for _, n := range c.people[from:to] {
			res.Items = append(res.Items, c.holder(n))
		}
		if to < len(c.people) {
			res.Next = strconv.Itoa(to)
		}
		return res.Build()
	case rstr.ProfileSourceService_List_FullMethodName:
		res := rstr.ProfileSourceListResponse_builder{}
		for _, f := range in.(*rstr.ProfileSourceListRequest).GetFilters() {
			c.looked++
			for _, p := range c.providers {
				if row := c.rows[pair{string(f.GetHolder().GetId()), string(p.GetId())}]; row != nil {
					res.Items = append(res.Items, row)
				}
			}
		}
		return res.Build()
	case rstr.ProfileSourceService_Add_FullMethodName:
		q := in.(*rstr.ProfileSourceAddRequest)
		for _, p := range c.providers {
			if q.GetProvider().Picks(p) {
				h := rstr.Holder_builder{Tenant: c.tenant, Id: q.GetHolder().GetId()}.Build()
				return c.put(h, p, q.GetWorkspace(), q.GetSubject(), q.GetAnchorId(), q.GetValues())
			}
		}
	case rstr.ProfileSourceService_Erase_FullMethodName:
		for k, row := range c.rows {
			if in.(*rstr.ProfileSourceRef).Picks(row) {
				delete(c.rows, k)
			}
		}
		return new(rstr.ProfileSourceEraseResponse)
	case rstr.ConnectionService_Get_FullMethodName:
		return rstr.Connection_builder{Tenant: c.tenant, Name: "github", Issuer: "https://github.com"}.Build()
	case rstr.IdentityService_List_FullMethodName:
		id := in.(*rstr.IdentityListRequest).GetFilters()[0].GetHolder().GetId()
		return rstr.IdentityListResponse_builder{Items: []*rstr.Identity{rstr.Identity_builder{
			Id: []byte("anchor"), Holder: rstr.Holder_builder{Id: id}.Build(), TenantId: c.tenant.GetId(), Provider: "github", Subject: string(id),
		}.Build()}}.Build()
	case rstr.EmailService_List_FullMethodName:
		id := in.(*rstr.EmailListRequest).GetFilters()[0].GetHolder().GetId()
		return rstr.EmailListResponse_builder{Items: []*rstr.Email{rstr.Email_builder{
			Id: []byte("anchor"), Holder: rstr.Holder_builder{Id: id}.Build(), TenantId: c.tenant.GetId(),
			Address: string(id) + "@example.org", DateVerified: timestamppb.Now(),
		}.Build()}}.Build()
	}
	c.Fatalf("unexpected call %s", method)
	return nil
}

func (c *community) provide(r *http.Request) (*http.Response, error) {
	c.sent = append(c.sent, credential{r.URL.Host, r.Header.Get("Authorization")})
	if r.URL.Host == c.shut {
		return answer(429, ""), nil
	}
	who := strings.TrimPrefix(r.URL.Path, "/user/")
	if r.URL.Host == "slack.com" {
		who = strings.TrimPrefix(r.URL.Query().Get("user"), "U") + strings.TrimSuffix(r.URL.Query().Get("email"), "@example.org")
	}
	n, err := strconv.Atoi(who)
	require.NoError(c, err)
	c.asked = append(c.asked, n)
	c.allow--
	slack := r.URL.Host == "slack.com"
	switch {
	case c.outage:
		return answer(500, ""), nil
	case c.allow < 0 && slack:
		return answer(200, `{"ok":false,"error":"ratelimited"}`), nil
	case c.allow < 0:
		return answer(429, ""), nil
	case slices.Contains(c.broken, n):
		return answer(200, "broken"), nil
	case slices.Contains(c.nobody, n) && slack:
		return answer(200, `{"ok":false,"error":"users_not_found"}`), nil
	case slices.Contains(c.nobody, n):
		return answer(404, ""), nil
	case slack:
		return answer(200, fmt.Sprintf(`{"ok":true,"user":{"id":"U%d","team_id":"T1","profile":{"email":"%d@example.org","display_name":"Kim"}}}`, n, n)), nil
	}
	return answer(200, fmt.Sprintf(`{"id":%d,"type":"User","name":"Kim"}`, n)), nil
}

func TestWhoeverHasNoSnapshotIsAskedAboutFirst(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 6, "github")
	c.has(1, 2, 3, 5)
	asked, report, err := c.pass(c.job(), 3)
	x.ErrorIs(err, ErrLimited)
	x.Equal([]int{4, 6, 1, 2}, asked) // the last was answered with the limit
	x.Equal(Report{Updated: 2, Unchanged: 1, Failed: 3}, report)
}

func TestASnapshotMadeInAPassIsNotAskedAboutAgainInIt(t *testing.T) {
	for _, kind := range []string{"github", "slack"} {
		t.Run(kind, func(t *testing.T) {
			x := require.New(t)
			c := newCommunity(t, 3, kind)
			c.has(1)
			asked, report, err := c.pass(c.job(), 1000)
			x.NoError(err)
			x.Equal([]int{2, 3, 1}, asked)
			x.Equal(Report{Updated: 2, Unchanged: 1}, report)
		})
	}
}

func TestPassesOfOneJobReachEverybodyPastALimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
		with func(*community)
	}{
		{"with no snapshot", "github", func(c *community) { c.nobody = c.people }},
		{"with a snapshot", "github", func(c *community) { c.has(c.people...) }},
		{"with no snapshot at Slack", "slack", func(c *community) { c.nobody = c.people }},
		{"with a snapshot at Slack", "slack", func(c *community) { c.has(c.people...) }},
		{"each with a source of their own", "", func(c *community) {
			for _, n := range c.people {
				c.define(c.holder(n), rstr.ProfileProviderSpec_builder{Kind: "github"}.Build())
			}
			c.has(c.people...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c := newCommunity(t, 5, strings.Fields(tc.kind)...)
			tc.with(c)
			j := c.job()
			for _, want := range [][]int{{1, 2, 3}, {3, 4, 5}, {5, 1, 2}, {2, 3, 4}} {
				asked, report, err := c.pass(j, 2)
				x.ErrorIs(err, ErrLimited)
				x.Equal(want, asked) // the last was answered with the limit
				x.Equal(Report{Unchanged: 2, Failed: 3}, report)
			}
			// A command run once has no pass before it to go on from.
			for range 3 {
				asked, _, err := c.pass(c.job(), 2)
				x.ErrorIs(err, ErrLimited)
				x.Equal([]int{1, 2, 3}, asked)
			}
		})
	}
}

func TestAPersonalSlackSourceGoesRoundWithTheWorkspaceItSelects(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 5, "slack")
	shared := uuid.UUID(c.providers[0].GetId()).String()
	for _, n := range c.people {
		c.define(c.holder(n), rstr.ProfileProviderSpec_builder{Kind: "slack", SlackProvider: shared}.Build())
	}
	c.has(c.people...)
	j := c.job()
	for _, want := range [][]int{{1, 2, 3}, {3, 4, 5}, {5, 1, 2}} {
		asked, report, err := c.pass(j, 2)
		x.ErrorIs(err, ErrLimited)
		x.Equal(want, asked)
		x.Equal(Report{Unchanged: 4, Failed: 6}, report)
	}
}

func TestPeopleAProviderGivesNothingForDoNotHoldUpTheRest(t *testing.T) {
	for _, tc := range []struct {
		name string
		with func(*community)
	}{
		{"it knows nobody", func(c *community) { c.nobody = []int{1, 2, 3} }},
		{"it fails every time", func(c *community) { c.broken = []int{1, 2, 3} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c := newCommunity(t, 5, "github")
			tc.with(c)
			c.has(4, 5)
			j := c.job()
			for _, want := range [][]int{{1, 2, 3}, {3, 4, 5}, {5, 1, 2}, {2, 3, 4}} {
				asked, _, err := c.pass(j, 2)
				x.ErrorIs(err, ErrLimited)
				x.Equal(want, asked) // the last was answered with the limit
			}
			// A command run once does not know whom it asked about before.
			for range 3 {
				asked, _, err := c.pass(c.job(), 2)
				x.ErrorIs(err, ErrLimited)
				x.Equal([]int{1, 2, 3}, asked)
			}
		})
	}
}

func TestSomebodyWhoseSnapshotWasClearedIsNotAskedAboutFirst(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 2, "github")
	c.has(1, 2)
	c.nobody = []int{2}
	j := c.job()
	_, report, err := c.pass(j, 1000)
	x.NoError(err)
	x.Equal(Report{Unchanged: 1, Cleared: 1}, report)
	asked, report, err := c.pass(j, 1000)
	x.NoError(err)
	x.Equal([]int{1, 2}, asked)
	x.Equal(Report{Unchanged: 2}, report)
}

func TestEachIntegrationGoesOnWhereItsOwnLimitStoppedIt(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 5, "github", "slack")
	c.has(c.people...)
	c.shut = "api.github.com"
	j := c.job()
	for _, want := range [][]int{{1, 2, 3}, {3, 4, 5}, {5, 1, 2}} {
		asked, report, err := c.pass(j, 2)
		x.ErrorIs(err, ErrLimited)
		x.Equal(want, asked)
		x.Equal(Report{Unchanged: 2, Failed: 8}, report)
	}
}

func TestGoingRoundReadsNoSnapshotWhereNobodyIsLeftToHandle(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 6, "github")
	c.has(4, 5, 6)
	j := c.job()
	asked, _, err := c.pass(j, 2)
	x.ErrorIs(err, ErrLimited)
	x.Equal([]int{1, 2, 3}, asked)
	c.looked = 0
	asked, _, err = c.pass(j, 1000)
	x.NoError(err)
	x.Equal([]int{3, 4, 5, 6, 1, 2}, asked)
	// The first walk looks at 3 to 6 and then 1 and 2. The second begins at 4,
	// looks at 4 to 6 and then 1 and 2, and 3 was handled in the first.
	x.Equal(6+5, c.looked)
}

func TestAWalkNobodyWasAskedInGoesOnWhereItWas(t *testing.T) {
	for _, kind := range []string{"github", "slack"} {
		t.Run(kind, func(t *testing.T) {
			x := require.New(t)
			c := newCommunity(t, 3, kind)
			c.has(1, 2, 3)
			j := c.job()
			asked, _, err := c.pass(j, 1)
			x.ErrorIs(err, ErrLimited)
			x.Equal([]int{1, 2}, asked)
			// The newcomer meets the limit, and it holds for everybody after.
			c.people = append(c.people, 4)
			asked, report, err := c.pass(j, 0)
			x.ErrorIs(err, ErrLimited)
			x.Equal([]int{4}, asked)
			x.Equal(Report{Failed: 4}, report)
			asked, _, err = c.pass(j, 1000)
			x.NoError(err)
			x.Equal([]int{4, 2, 3, 1}, asked)
			asked, _, err = c.pass(j, 1000)
			x.NoError(err)
			x.Equal([]int{1, 2, 3, 4}, asked)
		})
	}
}

func TestAPassStoppedAtSomebodyGoneBeginsAtTheStart(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 5, "github")
	c.has(c.people...)
	j := c.job()
	_, _, err := c.pass(j, 2)
	x.ErrorIs(err, ErrLimited)
	c.people = slices.Delete(c.people, 2, 3)
	asked, report, err := c.pass(j, 1000)
	x.NoError(err)
	x.Equal([]int{1, 2, 4, 5}, asked)
	x.Equal(Report{Unchanged: 4}, report)
}

func TestAFailureThatIsNoLimitLeavesWhereTheNextPassBegins(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 5, "github")
	c.has(c.people...)
	j := c.job()
	c.outage = true
	asked, report, err := c.pass(j, 1000)
	x.ErrorIs(err, errPartial)
	x.NotErrorIs(err, ErrLimited)
	x.Equal([]int{1, 2, 3, 4, 5}, asked)
	x.Equal(Report{Failed: 5}, report)
	c.outage = false
	asked, _, err = c.pass(j, 2)
	x.ErrorIs(err, ErrLimited)
	x.Equal([]int{1, 2, 3}, asked)
	// A pass that could not read the directory has nowhere new to go on from.
	c.unread = true
	asked, _, err = c.pass(j, 1000)
	x.ErrorIs(err, errRead)
	x.Empty(asked)
	c.unread = false
	asked, _, err = c.pass(j, 1000)
	x.NoError(err)
	x.Equal([]int{3, 4, 5, 1, 2}, asked)
}

func TestTheGitHubTokenIsSentToGitHubAlone(t *testing.T) {
	x := require.New(t)
	c := newCommunity(t, 1, "github", "slack")
	j := c.job()
	_, _, err := c.pass(j, 1000)
	x.NoError(err)
	x.ElementsMatch([]credential{{"api.github.com", ""}, {"slack.com", "Bearer workspace-credential"}}, c.sent)
	c.sent = nil
	j.GithubToken = fakeGithubToken
	_, _, err = c.pass(j, 1000)
	x.NoError(err)
	x.ElementsMatch([]credential{{"api.github.com", "Bearer " + fakeGithubToken}, {"slack.com", "Bearer workspace-credential"}}, c.sent)
}
