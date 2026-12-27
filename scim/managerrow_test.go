package scim_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

// before runs what it is told to ahead of the next call that writes a
// relation, once, and answers the call with the error that gives, if any.
type before struct {
	mu   sync.Mutex
	next func() error
}

func (b *before) set(f func() error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next = f
}

func (b *before) intercept(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	switch info.FullMethod {
	case rstr.RelationService_Add_FullMethodName, rstr.RelationService_Update_FullMethodName:
		b.mu.Lock()
		f := b.next
		b.next = nil
		b.mu.Unlock()
		if f != nil {
			if err := f(); err != nil {
				return nil, err
			}
		}
	}

	return next(ctx, req)
}

func unavailable() error { return status.Error(codes.Unavailable, "cut") }

// relation is the one row somebody has about somebody else, or nil.
func (d *deployment) relation(t *testing.T, holder, other string) *rstr.Relation {
	t.Helper()
	vs, err := d.s.Ungated.Relation().List(t.Context(), rstr.RelationListRequest_builder{
		Filters: []*rstr.RelationFilter{rstr.RelationFilter_builder{Holder: rstr.HolderRef_builder{Id: mustId(t, holder)}.Build()}.Build()},
	}.Build())
	require.NoError(t, err)
	for _, v := range vs.GetItems() {
		if string(v.GetOther().GetId()) == string(mustId(t, other)) {
			return v
		}
	}

	return nil
}

// relates is an operator writing what somebody is to somebody.
func (d *deployment) relates(t *testing.T, holder, other string, labels map[string]string) *rstr.Relation {
	t.Helper()
	v, err := d.s.Ungated.Relation().Add(t.Context(), rstr.RelationAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: mustId(t, holder)}.Build(),
		Other:  rstr.HolderRef_builder{Id: mustId(t, other)}.Build(),
		Labels: labels,
	}.Build())
	require.NoError(t, err)

	return v
}

// managed is the directory saying who somebody reports to under key, and
// nobody where `who` is empty.
func (d *deployment) managed(t *testing.T, key, holder, who string) (int, map[string]any) {
	t.Helper()
	op := map[string]any{"op": "Replace", "path": enterprise + ":manager", "value": who}
	if who == "" {
		op = map[string]any{"op": "Remove", "path": enterprise + ":manager"}
	}
	code, got, _ := d.call(t, key, http.MethodPatch, scim.Base+"/Users/"+holder, patchOf(op))

	return code, got
}

// TestAManagerIsWrittenIntoTheRowSomebodyElseWrote: the word `manager` goes
// into and comes out of a row that says something else by one write of that
// row, which keeps its identifier and what else it says, values and all.
//
// The row was erased and made again. A request that ended between the two left
// no row, and sent again it made one saying `manager` alone: that fred
// mentors erin, which an operator had written, was gone.
func TestAManagerIsWrittenIntoTheRowSomebodyElseWrote(t *testing.T) {
	cut := &before{}
	d := stand(t, grpc.ChainUnaryInterceptor(cut.intercept))
	x := require.New(t)
	erin, fred := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid)
	mentor := map[string]string{"mentor": "since 2024"}
	both := map[string]string{"mentor": "since 2024", "manager": ""}
	row := d.relates(t, erin, fred, mentor)

	says := func(want map[string]string, why string) {
		t.Helper()
		v := d.relation(t, erin, fred)
		x.NotNil(v, why)
		x.Equal(want, v.GetLabels(), why)
		x.Equal(row.GetId(), v.GetId(), "the same row")
	}

	cut.set(unavailable)
	code, got := d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusServiceUnavailable, code, "%v", got)
	says(mentor, "a write that failed changed nothing")
	code, got = d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	says(both, "and sent again it is written beside what was there")

	cut.set(unavailable)
	code, got = d.managed(t, d.key, erin, "")
	x.Equal(http.StatusServiceUnavailable, code, "%v", got)
	says(both, "nor does one that takes the word out")
	code, got = d.managed(t, d.key, erin, "")
	x.Equal(http.StatusOK, code, "%v", got)
	says(mentor, "and sent again the word is out, and nothing else")
}

// TestAManagerIsNotWrittenOverARowThatMoved: a row somebody else changed
// between the endpoint's read and its write is not written, which is `409`,
// and sent again the word is written beside what they said.
func TestAManagerIsNotWrittenOverARowThatMoved(t *testing.T) {
	cut := &before{}
	d := stand(t, grpc.ChainUnaryInterceptor(cut.intercept))
	x := require.New(t)
	erin, fred := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid)
	row := d.relates(t, erin, fred, map[string]string{"mentor": "since 2024"})

	now := map[string]string{"mentor": "since 2024", "buddy": "first week"}
	cut.set(func() error {
		_, err := d.s.Ungated.Relation().Update(context.Background(), rstr.RelationUpdateRequest_builder{
			Ref: rstr.RelationRef_builder{Id: row.GetId()}.Build(), Labels: now, DateUpdated: row.GetDateUpdated(),
		}.Build())

		return err
	})
	code, got := d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusConflict, code, "%v", got)
	x.Nil(got["scimType"])
	x.Equal(now, d.relation(t, erin, fred).GetLabels())

	code, got = d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	v := d.relation(t, erin, fred)
	x.Equal(map[string]string{"mentor": "since 2024", "buddy": "first week", "manager": ""}, v.GetLabels())
	x.Equal(row.GetId(), v.GetId())
}

// TestAKeyThatUpdatesNoRelationStillKeepsAManager: a key minted before the
// endpoint updated a relation has the row erased and made again, with all it
// said, and the log says so once a request and what mints a key that does not.
func TestAKeyThatUpdatesNoRelationStillKeepsAManager(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred, gina := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid), d.someone(t, "gina", ginaOid)
	old := d.mint(t, mustId(t, d.self(t)), "old", slices.DeleteFunc(slices.Clone(scim.Methods), func(m string) bool {
		return m == rstr.RelationService_Update_FullMethodName
	}))
	d.relates(t, erin, fred, map[string]string{"mentor": "since 2024"})
	d.relates(t, erin, gina, map[string]string{"buddy": "first week"})

	said := func() int {
		n := 0
		for _, l := range d.log.lines() {
			if strings.Contains(l, "does not hold RelationService/Update") {
				x.Contains(l, "roster scim provision")
				n++
			}
		}

		return n
	}
	said()

	code, got := d.managed(t, old, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	x.Equal(map[string]string{"mentor": "since 2024", "manager": ""}, d.relation(t, erin, fred).GetLabels())
	x.Equal(1, said())

	// Out of one row and into another, which is two rows made again.
	code, got = d.managed(t, old, erin, gina)
	x.Equal(http.StatusOK, code, "%v", got)
	x.Equal(map[string]string{"mentor": "since 2024"}, d.relation(t, erin, fred).GetLabels())
	x.Equal(map[string]string{"buddy": "first week", "manager": ""}, d.relation(t, erin, gina).GetLabels())
	x.Equal(1, said(), "once a request")

	code, got = d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	x.Zero(said(), "and a key that does says nothing")
}

// TestARowThatSaidManagerAloneGoesWithTheManager: a row whose only word was
// `manager` is erased when somebody else is their manager, and the new one has
// a row.
func TestARowThatSaidManagerAloneGoesWithTheManager(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred, gina := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid), d.someone(t, "gina", ginaOid)

	code, got := d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	code, got = d.managed(t, d.key, erin, gina)
	x.Equal(http.StatusOK, code, "%v", got)
	x.Nil(d.relation(t, erin, fred))
	x.Equal(map[string]string{"manager": ""}, d.relation(t, erin, gina).GetLabels())
}

// TestARelationsLabelsAreReplacedWhole: what `Relation.Update` is handed is
// all the row says afterwards, which is what lets a word be taken out by it.
func TestARelationsLabelsAreReplacedWhole(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid)
	row := d.relates(t, erin, fred, map[string]string{"mentor": "since 2024", "manager": ""})

	_, err := d.s.Ungated.Relation().Update(t.Context(), rstr.RelationUpdateRequest_builder{
		Ref: rstr.RelationRef_builder{Id: row.GetId()}.Build(), Labels: map[string]string{"mentor": "since 2025"}, DateUpdated: row.GetDateUpdated(),
	}.Build())
	x.NoError(err)
	x.Equal(map[string]string{"mentor": "since 2025"}, d.relation(t, erin, fred).GetLabels())
}

// TestAManagersRowErasedInBetweenIsNoRefusal: a row erased between the
// endpoint's read and its write has nothing left to keep. Taking the word out
// of it is done, and putting the word in makes a row that says `manager` alone;
// neither is the `404` a directory would read as erin gone.
func TestAManagersRowErasedInBetweenIsNoRefusal(t *testing.T) {
	cut := &before{}
	d := stand(t, grpc.ChainUnaryInterceptor(cut.intercept))
	x := require.New(t)
	erin, fred := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid)
	erased := func(row *rstr.Relation) func() error {
		return func() error {
			_, err := d.s.Ungated.Relation().Erase(context.Background(), rstr.RelationRef_builder{Id: row.GetId()}.Build())

			return err
		}
	}

	row := d.relates(t, erin, fred, map[string]string{"mentor": "since 2024"})
	cut.set(erased(row))
	code, got := d.managed(t, d.key, erin, fred)
	x.Equal(http.StatusOK, code, "%v", got)
	v := d.relation(t, erin, fred)
	x.NotNil(v)
	x.Equal(map[string]string{"manager": ""}, v.GetLabels(), "what the operator erased stays erased")
	x.NotEqual(row.GetId(), v.GetId())

	x.NoError(erased(v)())
	row = d.relates(t, erin, fred, map[string]string{"mentor": "since 2024", "manager": ""})
	cut.set(erased(row))
	code, got = d.managed(t, d.key, erin, "")
	x.Equal(http.StatusOK, code, "%v", got)
	x.Nil(d.relation(t, erin, fred))
}
