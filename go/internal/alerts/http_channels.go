package alerts

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// NewChannelBody is the body of the create route of channels.
type NewChannelBody struct {
	Name       string   `json:"name" doc:"Name of the channel, unique in the project, 1 to 120 characters after trimming."`
	Type       string   `json:"type" enum:"email,slack,webhook" doc:"How the channel sends; it cannot change."`
	Recipients []string `json:"recipients,omitempty" maxItems:"10" nullable:"false" doc:"Email only: ids of 1 to 10 members of the organization with a verified email."`
	URL        string   `json:"url,omitempty" maxLength:"2048" doc:"Slack and webhook only: where to send. It is never returned."`
}

// ChannelPatchBody is the body of the update route of channels.
type ChannelPatchBody struct {
	Name       *string  `json:"name,omitempty" doc:"New name, 1 to 120 characters after trimming."`
	Recipients []string `json:"recipients,omitempty" maxItems:"10" nullable:"false" doc:"New recipients of an email channel."`
	URL        *string  `json:"url,omitempty" maxLength:"2048" doc:"New URL of a Slack or webhook channel."`
}

type (
	channelInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		ChannelID string `path:"channelId" minLength:"1" doc:"The channel: an id from listAlertChannels."`
	}
	createChannelInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewChannelBody
	}
	updateChannelInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		ChannelID string `path:"channelId" minLength:"1" doc:"The channel: an id from listAlertChannels."`
		Body      ChannelPatchBody
	}
)

// channelWithSecret is a channel and the signing secret that was just made for it, "" for none.
type channelWithSecret struct {
	channel Channel
	secret  string
}

const (
	channelsPath = "/projects/{projectId}/alert-channels"
	channelPathT = channelsPath + "/{channelId}"
)

func registerChannels(a *api.API, s *Service) {
	registerChannelReads(a, s)
	registerChannelChanges(a, s)
	registerChannelActions(a, s)
}

func registerChannelReads(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *projectInput) ([]Channel, error) {
		return s.ListChannels(ctx, c, in.ProjectID)
	}
	api.Register(a, read(operation("listAlertChannels", http.MethodGet, channelsPath, "Alert channels of a project",
		"Oldest first, each with its last delivery. URLs and secrets are never returned.", apierr.NotFound).
		Columns("id", "name", "type", "hint", "secretState"),
		"The channels the alert rules of a project send to (email, Slack, webhook), with their last delivery."),
		guard.Can(resource, "read"), api.RespondList(list, toChannel))
	get := func(ctx context.Context, c tenant.Context, in *channelInput) (Channel, error) {
		return s.GetChannel(ctx, c, in.ProjectID, in.ChannelID)
	}
	api.Register(a, operation("getAlertChannel", http.MethodGet, channelPathT, "One alert channel",
		"The channel with its last delivery.", apierr.NotFound),
		guard.Can(resource, "read"), api.Respond(get, toChannel))
}

func registerChannelChanges(a *api.API, s *Service) {
	add := func(ctx context.Context, c tenant.Context, in *createChannelInput) (channelWithSecret, error) {
		channel, secret, err := s.CreateChannel(ctx, c, in.ProjectID, NewChannel{
			Name: in.Body.Name, Type: in.Body.Type, URL: in.Body.URL, Recipients: in.Body.Recipients,
		})
		return channelWithSecret{channel, secret}, err
	}
	change := func(ctx context.Context, c tenant.Context, in *updateChannelInput) (Channel, error) {
		return s.UpdateChannel(ctx, c, in.ProjectID, in.ChannelID, ChannelPatch{
			Name: in.Body.Name, URL: in.Body.URL, Recipients: in.Body.Recipients,
		})
	}
	remove := func(ctx context.Context, c tenant.Context, in *channelInput) error {
		return s.DeleteChannel(ctx, c, in.ProjectID, in.ChannelID)
	}
	create := creation(operation("createAlertChannel", http.MethodPost, channelsPath, "Add an alert channel",
		"A webhook answers with its `signingSecret`, which is not shown again. 409 `CONFLICT` when the name is in use or email is not configured. Owner and admin.",
		apierr.NotFound, apierr.Conflict))
	api.Register(a, create, guard.Can(resource, "configure"), api.Respond(add, toChannelSecret))
	api.Register(a, operation("updateAlertChannel", http.MethodPatch, channelPathT, "Change an alert channel",
		"Name and destination; the type stays. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "configure"), api.Respond(change, toChannel))
	registerDeletion(a, operation("deleteAlertChannel", http.MethodDelete, channelPathT, "Delete an alert channel",
		"It is removed from its rules. Owner and admin.", apierr.NotFound), remove)
}

func registerChannelActions(a *api.API, s *Service) {
	test := func(ctx context.Context, c tenant.Context, in *channelInput) (TestResult, error) {
		return s.TestChannel(ctx, c, in.ProjectID, in.ChannelID)
	}
	api.Register(a, operation("testAlertChannel", http.MethodPost, channelPathT+"/test", "Send a test message",
		"Sends an `alert.test` message now and says whether it arrived; 200 also when it did not. Owner and admin.",
		apierr.NotFound, apierr.Conflict, apierr.RateLimited),
		guard.Can(resource, "configure"), api.Respond(test, toChannelTest))
	rotate := func(ctx context.Context, c tenant.Context, in *channelInput) (channelWithSecret, error) {
		channel, secret, err := s.RotateSecret(ctx, c, in.ProjectID, in.ChannelID)
		return channelWithSecret{channel, secret}, err
	}
	api.Register(a, operation("rotateAlertChannelSecret", http.MethodPost, channelPathT+"/rotate-secret",
		"New signing secret of a webhook", "The old secret stops signing at once. Owner and admin.", apierr.NotFound),
		guard.Can(resource, "configure"), api.Respond(rotate, toChannelSecret))
}
