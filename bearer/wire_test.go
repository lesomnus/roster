package bearer_test

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// TestTheTokenCheckImportsNothingButTheStandardLibrary: it is the reason this
// is a package beside `standing` and `reach`, so `go list -deps` is asked, which
// is what the linker follows. `rstr/wire` is words and imports nothing, and
// `rstr` itself is what must not be here.
func TestTheTokenCheckImportsNothingButTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"github.com/lesomnus/roster/bearer", "github.com/lesomnus/roster/rstr/wire"}, strings.Fields(string(out)))
}

// TestEachFieldReadIsAFieldOfRosters: nothing here is generated, so this is
// what a compiler would have said. Each message names one of roster's, each of
// its fields is one of that message's by the name protojson writes and of a kind
// its Go type reads, and a message inside it is the one that field is of.
func TestEachFieldReadIsAFieldOfRosters(t *testing.T) {
	names := map[reflect.Type]string{}
	for name, v := range bearer.Messages {
		names[reflect.TypeOf(v)] = name
	}
	for name, v := range bearer.Messages {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			f := typ.Field(i)
			at := name + "." + f.Name
			fd := d.(protoreflect.MessageDescriptor).Fields().ByJSONName(f.Tag.Get("json"))
			require.NotNil(t, fd, "%s: roster has no field written %q", at, f.Tag.Get("json"))

			got := fd.Kind().String()
			if fd.Message() != nil {
				got = string(fd.Message().FullName())
			}
			if fd.IsList() {
				got = "repeated " + got
			}
			want, ok := map[string]string{
				"string": "string", "bool": "bool", "[]uint8": "bytes", "[]string": "repeated string",
				"time.Time": "google.protobuf.Timestamp",
			}[f.Type.String()]
			if !ok {
				want = names[f.Type]
			}
			require.Equal(t, want, got, at)
		}
	}
}

// TestWhatIsWrittenAgainIsRosters: the methods this package names without the
// generated names of them, and the clocks it says are `standing`'s.
func TestWhatIsWrittenAgainIsRosters(t *testing.T) {
	x := require.New(t)
	x.Equal([]string{
		pdpb.TokenService_Introspect_FullMethodName,
		rstr.HolderService_Reaches_FullMethodName,
		rstr.HolderService_Get_FullMethodName,
	}, bearer.Methods)
	x.Contains(reach.Methods, rstr.HolderService_Reaches_FullMethodName)

	x.Equal(standing.HeldTtl, bearer.Ttl)
	x.Equal(standing.HeldRetry, bearer.Retry)
	x.Equal(standing.HeldWait, bearer.Wait)
}

// TestAPatternCoversWhatPaydaysDoes: every string here against every other, so
// the two rules part on none of them.
func TestAPatternCoversWhatPaydaysDoes(t *testing.T) {
	vs := []string{
		"", "/", "//", "*", "/*", "/*/*", "/*.*/*", "/*.*/Get", "/*.Asset/*",
		"/loft.Asset/Get", "/loft.Asset/*", "/loft.*/*", "/loft.*/Get", "/loft.Asset/List", "/loft.Book/Get",
		"/loft.v1.Asset/Get", "/loft.v1.*/*", "/loft.*/v1", "/a.b.c.D/E", "/a.b.*/*", "/a.*.D/E",
		"loft.Asset/Get", "/Asset/Get", "/Asset/*", "/.Asset/Get", "/loft./Get", "/loft.Asset/", "/loft.Asset",
		"/loft.Asset/Get/More", "/loft.Asset/*/*", "/loft.As*/Get", "/loft.Asset/G*", "/loft.Asset/Get ",
	}
	for _, held := range vs {
		for _, want := range vs {
			require.Equal(t, frame.Covers(held, want), bearer.Covers(held, want), "%q covers %q", held, want)
		}
	}
}
