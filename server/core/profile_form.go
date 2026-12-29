package core

import (
	"context"

	"github.com/lesomnus/payday/pderr"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

type formProfileProvider struct {
	app.ProfileProviderServiceServer
}
type formProfileSource struct{ app.ProfileSourceServiceServer }

func (s form) ProfileProvider() app.ProfileProviderServiceServer {
	return formProfileProvider{s.Next().ProfileProvider()}
}

func (s form) ProfileSource() app.ProfileSourceServiceServer {
	return formProfileSource{s.Next().ProfileSource()}
}

func (s formProfileProvider) Add(ctx context.Context, req *app.ProfileProviderAddRequest) (*app.ProfileProvider, error) {
	return held(ctx, req, s.ProfileProviderServiceServer.Add)
}

func (s formProfileProvider) Patch(ctx context.Context, req *app.ProfileProviderPatchRequest) (*app.ProfileProvider, error) {
	return held(ctx, req, s.ProfileProviderServiceServer.Patch)
}

func validProfileSource(workspace, subject string, v *app.ProfileValues) error {
	if err := bounded(sized("workspace", workspace, MaxIdentifier), sized("subject", subject, MaxSubject)); err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	if err := portrait.CheckURL(v.GetPicture()); err != nil {
		return pderr.Invalidf("values.picture", "%s", err)
	}
	return personal(app.Profile_builder{
		DisplayName: v.GetDisplayName(), Picture: v.GetPicture(), TimeZone: v.GetTimeZone(), Locale: v.GetLocale(),
		Department: v.GetDepartment(), Title: v.GetTitle(), EmployeeNo: v.GetEmployeeNo(),
	}.Build(), nil)
}

func (s formProfileSource) Add(ctx context.Context, req *app.ProfileSourceAddRequest) (*app.ProfileSource, error) {
	if err := validProfileSource(req.GetWorkspace(), req.GetSubject(), req.GetValues()); err != nil {
		return nil, err
	}
	return held(ctx, req, s.ProfileSourceServiceServer.Add)
}

func (s formProfileSource) Patch(ctx context.Context, req *app.ProfileSourcePatchRequest) (*app.ProfileSource, error) {
	if err := validProfileSource(req.GetWorkspace(), req.GetSubject(), req.GetValues()); err != nil {
		return nil, err
	}
	return held(ctx, req, s.ProfileSourceServiceServer.Patch)
}
