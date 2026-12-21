package connector

import (
	"context"
	"fmt"
	"strings"
	"time"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	resourceSdk "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/conductorone/baton-sdk/pkg/uhttp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type apiAccessTokenBuilder struct {
	client   *graphQLClient
	org      string
	pageSize int
}

func (b *apiAccessTokenBuilder) ResourceType(ctx context.Context) *v2.ResourceType {
	return apiAccessTokenResourceType
}

func (b *apiAccessTokenBuilder) List(
	ctx context.Context,
	parentResourceID *v2.ResourceId,
	opts resourceSdk.SyncOpAttrs,
) ([]*v2.Resource, *resourceSdk.SyncOpResults, error) {
	if b.client == nil {
		return nil, nil, fmt.Errorf("baton-buildkite: GraphQL client is not initialized")
	}

	tokens, nextCursor, rateLimitData, err := b.client.ListOrganizationAPIAccessTokens(ctx, b.org, opts.PageToken.Token, b.pageSize)
	if err != nil {
		return nil, nil, wrapAPIAccessTokenError(b.org, err)
	}

	resources := make([]*v2.Resource, 0, len(tokens))
	for _, token := range tokens {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("baton-buildkite: API access tokens sync canceled: %w", err)
		}

		res, err := apiAccessTokenResource(token)
		if err != nil {
			return nil, nil, fmt.Errorf("baton-buildkite: failed to create API access token resource: %w", err)
		}
		resources = append(resources, res)
	}

	var annos annotations.Annotations
	if hasRateLimitData(rateLimitData) {
		annos.WithRateLimiting(rateLimitData)
	}

	return resources, &resourceSdk.SyncOpResults{
		NextPageToken: nextCursor,
		Annotations:   annos,
	}, nil
}

// Entitlements returns an empty slice since organization API access tokens are read-only resources.
func (b *apiAccessTokenBuilder) Entitlements(_ context.Context, _ *v2.Resource, _ resourceSdk.SyncOpAttrs) ([]*v2.Entitlement, *resourceSdk.SyncOpResults, error) {
	return nil, nil, nil
}

// Grants returns an empty slice since organization API access tokens are read-only resources.
func (b *apiAccessTokenBuilder) Grants(_ context.Context, _ *v2.Resource, _ resourceSdk.SyncOpAttrs) ([]*v2.Grant, *resourceSdk.SyncOpResults, error) {
	return nil, nil, nil
}

func apiAccessTokenResource(token organizationAPIAccessToken) (*v2.Resource, error) {
	tokenID := token.UUID
	if tokenID == "" {
		tokenID = token.ID
	}
	if tokenID == "" {
		return nil, fmt.Errorf("API access token is missing both uuid and id")
	}

	description := ""
	if token.Description != nil {
		description = strings.TrimSpace(*token.Description)
	}

	displayName := description
	if displayName == "" {
		displayName = tokenID
	}

	traitOpts := []resourceSdk.SecretTraitOption{
		resourceSdk.WithSecretType(v2.SecretTrait_CREDENTIAL_TYPE_STATIC_SECRET),
		resourceSdk.WithSecretDetail("api_access_token"),
	}

	if token.ExpiresAt != nil && *token.ExpiresAt != "" {
		expiresAt, err := time.Parse(time.RFC3339Nano, *token.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("invalid expiresAt timestamp %q for token %s: %w", *token.ExpiresAt, tokenID, err)
		}
		traitOpts = append(traitOpts, resourceSdk.WithSecretExpiresAt(expiresAt))
	}

	if token.LastAccessedAt != nil && *token.LastAccessedAt != "" {
		lastUsedAt, err := time.Parse(time.RFC3339Nano, *token.LastAccessedAt)
		if err != nil {
			return nil, fmt.Errorf("invalid lastAccessedAt timestamp %q for token %s: %w", *token.LastAccessedAt, tokenID, err)
		}
		traitOpts = append(traitOpts, resourceSdk.WithSecretLastUsedAt(lastUsedAt))
	}

	if token.Owner != nil && token.Owner.UUID != "" {
		// Buildkite REST Members API and GraphQL User.uuid share the same user UUID.
		ownerID := &v2.ResourceId{
			ResourceType: userResourceType.Id,
			Resource:     token.Owner.UUID,
		}
		traitOpts = append(traitOpts,
			resourceSdk.WithSecretIdentityID(ownerID),
			resourceSdk.WithSecretCreatedByID(ownerID),
		)
	}

	resourceOpts := []resourceSdk.ResourceOption{
		resourceSdk.WithExternalID(&v2.ExternalId{Id: tokenID}),
		resourceSdk.WithAnnotation(&v2.SkipEntitlementsAndGrants{}),
	}

	if token.CreatedAt != "" {
		createdAt, err := time.Parse(time.RFC3339Nano, token.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("invalid createdAt timestamp %q for token %s: %w", token.CreatedAt, tokenID, err)
		}
		resourceOpts = append(resourceOpts, resourceSdk.WithResourceCreatedAt(createdAt))
	}

	if description != "" {
		resourceOpts = append(resourceOpts, resourceSdk.WithDescription(description))
	}

	profile := make(map[string]any)
	if description != "" {
		profile["description"] = description
	}
	if len(token.Scopes) > 0 {
		scopes := make([]any, 0, len(token.Scopes))
		for _, scope := range token.Scopes {
			scopes = append(scopes, scope)
		}
		profile["scopes"] = scopes
	}
	if token.IPAddress != nil && *token.IPAddress != "" {
		profile["ip_address"] = *token.IPAddress
	}
	if token.ID != "" {
		profile["graphql_id"] = token.ID
	}
	if len(profile) > 0 {
		resourceOpts = append(resourceOpts, resourceSdk.WithResourceProfile(profile))
	}

	return resourceSdk.NewSecretResource(
		displayName,
		apiAccessTokenResourceType,
		tokenID,
		traitOpts,
		resourceOpts...,
	)
}

func wrapAPIAccessTokenError(org string, err error) error {
	code := status.Code(err)
	if code == codes.PermissionDenied || code == codes.Unauthenticated {
		return uhttp.WrapErrors(
			code,
			fmt.Sprintf(
				"baton-buildkite: insufficient permissions to list organization API access tokens for org %q "+
					"(requires an API token with GraphQL API access and organization administrator privileges)",
				org,
			),
			err,
		)
	}
	return fmt.Errorf("baton-buildkite: failed to list organization API access tokens: %w", err)
}

func hasRateLimitData(rl *v2.RateLimitDescription) bool {
	if rl == nil {
		return false
	}
	return rl.GetLimit() > 0 || rl.GetRemaining() > 0 || rl.GetStatus() != v2.RateLimitDescription_STATUS_UNSPECIFIED
}

func newAPIAccessTokenBuilder(client *graphQLClient, org string) *apiAccessTokenBuilder {
	return &apiAccessTokenBuilder{
		client:   client,
		org:      org,
		pageSize: apiAccessTokensPageSize,
	}
}
