package account_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
)

// TestSomebodyChangesTheirOwnBannerAtTheirAccountPage is what the page asks of
// roster for a banner, through the delegation the session holds: the two
// methods are among what the app's delegation carries ([account.Methods]), so
// a person keeps one, reads it back, and takes it away, as themselves and with
// the version they read.
func TestSomebodyChangesTheirOwnBannerAtTheirAccountPage(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	password(t, d)

	b := d.browser(t, "contoso.test")
	code, body := b.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, body)

	ref := `{"id":"` + std(d.erin) + `"}`
	read := func() (version string, banner bool) {
		code, body := b.rpc(t, "/roster.HolderService/Get", `{"ref":`+ref+`}`)
		x.Equal(http.StatusOK, code, body)
		var v struct {
			DateUpdated string `json:"dateUpdated"`
			Banner      *struct {
				Variants []struct {
					File struct {
						Ref *struct {
							Digest string `json:"digest"`
						} `json:"ref"`
					} `json:"file"`
				} `json:"variants"`
			} `json:"banner"`
		}
		x.NoError(json.Unmarshal([]byte(body), &v))

		return v.DateUpdated, v.Banner != nil && len(v.Banner.Variants) > 0 &&
			v.Banner.Variants[0].File.Ref != nil && v.Banner.Variants[0].File.Ref.Digest != ""
	}
	change := func(image []byte) {
		version, _ := read()
		req, err := json.Marshal(map[string]any{"ref": json.RawMessage(ref), "dateUpdated": version, "image": image})
		x.NoError(err)
		code, body := b.rpc(t, "/roster.HolderService/ChangeBanner", string(req))
		x.Equal(http.StatusOK, code, body)
	}

	// Wide, and half of it transparent, which is what a page sends as it was
	// picked.
	m := image.NewNRGBA(image.Rect(0, 0, 6, 2))
	for i := range 6 {
		m.SetNRGBA(i, 0, color.NRGBA{R: 200, A: 255})
	}
	var img bytes.Buffer
	x.NoError(png.Encode(&img, m))

	change(img.Bytes())
	_, has := read()
	x.True(has, "the row refers to no banner")

	code, body = b.rpc(t, "/roster.HolderService/Banner", `{"ref":`+ref+`}`)
	x.Equal(http.StatusOK, code, body)
	var got struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
	}
	x.NoError(json.Unmarshal([]byte(body), &got))
	x.Equal("image/png", got.MediaType, "a banner with transparency is kept with it")
	x.NotEmpty(got.Digest)

	change([]byte{})
	_, has = read()
	x.False(has, "a banner taken away is still referred to")
	code, body = b.rpc(t, "/roster.HolderService/Banner", `{"ref":`+ref+`}`)
	x.Equal(http.StatusNotFound, code, body)
}
