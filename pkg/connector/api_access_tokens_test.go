package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/buildkite/go-buildkite/v4"
	"github.com/conductorone/baton-buildkite/pkg/config"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	"github.com/conductorone/baton-sdk/pkg/cli"
	"github.com/conductorone/baton-sdk/pkg/pagination"
	resourceSdk "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func extractSecretTrait(t *testing.T, r *v2.Resource) *v2.SecretTrait {
	t.Helper()
	st := &v2.SecretTrait{}
	annos := annotations.Annotations(r.GetAnnotations())
	ok, err := annos.Pick(st)
	if !assert.NoError(t, err) || !assert.True(t, ok, "expected SecretTrait annotation on resource %s", r.GetId().GetResource()) {
		t.FailNow()
	}
	return st
}

func TestAPIAccessTokenBuilder_PaginationAndFieldMapping(t *testing.T) {
	t.Parallel()

	var seenCursors []string
	var seenAuthHeaders []string
	var seenSlugs []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		seenAuthHeaders = append(seenAuthHeaders, r.Header.Get("Authorization"))

		var req graphQLRequest
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		slug, _ := req.Variables["slug"].(string)
		seenSlugs = append(seenSlugs, slug)

		after, _ := req.Variables["after"].(string)
		seenCursors = append(seenCursors, after)

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("RateLimit-Limit", "20000")
		w.Header().Set("RateLimit-Remaining", "19800")

		switch after {
		case "":
			_, _ = w.Write([]byte(`{
				"data": {
					"organization": {
						"apiAccessTokens": {
							"pageInfo": {
								"hasNextPage": true,
								"endCursor": "cursor-page-1"
							},
							"edges": [
								{
									"node": {
										"id": "QXBpQWNjZXNzVG9rZW4tLS0x",
										"uuid": "11111111-1111-1111-1111-111111111111",
										"description": "CI deploy token",
										"scopes": ["READ_BUILDS", "WRITE_BUILDS", "GRAPHQL"],
										"createdAt": "2025-01-15T10:00:00Z",
										"expiresAt": "2026-01-15T10:00:00Z",
										"lastAccessedAt": "2025-12-01T08:30:00Z",
										"ipAddress": "203.0.113.42",
										"owner": {
											"id": "VXNlci0tLWFsaWNl",
											"uuid": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
											"name": "Alice Example",
											"email": "alice@example.com"
										}
									}
								}
							]
						}
					}
				}
			}`))
		case "cursor-page-1":
			_, _ = w.Write([]byte(`{
				"data": {
					"organization": {
						"apiAccessTokens": {
							"pageInfo": {
								"hasNextPage": false,
								"endCursor": "cursor-page-2"
							},
							"edges": [
								{
									"node": {
										"id": "QXBpQWNjZXNzVG9rZW4tLS0y",
										"uuid": "22222222-2222-2222-2222-222222222222",
										"description": null,
										"scopes": ["READ_ORGANIZATIONS"],
										"createdAt": "2025-02-20T12:00:00Z",
										"expiresAt": null,
										"lastAccessedAt": null,
										"ipAddress": null,
										"owner": {
											"id": "VXNlci0tLWJvYg==",
											"uuid": "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
											"name": "Bob Example",
											"email": "bob@example.com"
										}
									}
								},
								{
									"node": {
										"id": "QXBpQWNjZXNzVG9rZW4tLS0z",
										"uuid": "33333333-3333-3333-3333-333333333333",
										"description": "Orphaned token",
										"scopes": [],
										"createdAt": "2025-03-01T00:00:00Z",
										"expiresAt": null,
										"lastAccessedAt": "2025-04-01T09:15:30Z",
										"ipAddress": "198.51.100.7",
										"owner": null
									}
								}
							]
						}
					}
				}
			}`))
		default:
			t.Errorf("unexpected cursor %q", after)
			http.Error(w, "unexpected cursor", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	gqlClient, err := newGraphQLClient(ctx, "bkua_test_token", server.URL)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	defer func() {
		assert.NoError(t, gqlClient.Close())
	}()

	builder := newAPIAccessTokenBuilder(gqlClient, "acme-corp")
	builder.pageSize = 1

	// Page 1.
	page1, res1, err := builder.List(ctx, nil, resourceSdk.SyncOpAttrs{})
	if !assert.NoError(t, err) || !assert.Len(t, page1, 1) || !assert.NotNil(t, res1) {
		t.FailNow()
	}
	assert.Equal(t, "cursor-page-1", res1.NextPageToken)

	// Verify token 1 (full metadata, expiry, last used, owner mapping).
	tok1 := page1[0]
	assert.Equal(t, "11111111-1111-1111-1111-111111111111", tok1.GetId().GetResource())
	assert.Equal(t, apiAccessTokenResourceType.GetId(), tok1.GetId().GetResourceType())
	assert.Equal(t, "CI deploy token", tok1.GetDisplayName())
	assert.Equal(t, "CI deploy token", tok1.GetDescription())
	assert.Equal(t, time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC), resourceSdk.GetCreatedAt(tok1).AsTime())

	st1 := extractSecretTrait(t, tok1)
	assert.Equal(t, v2.SecretTrait_CREDENTIAL_TYPE_STATIC_SECRET, st1.GetCredentialType())
	assert.Equal(t, "api_access_token", st1.GetCredentialDetail())
	if assert.NotNil(t, st1.GetExpiresAt()) {
		assert.Equal(t, time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC), st1.GetExpiresAt().AsTime())
	}
	if assert.NotNil(t, st1.GetLastUsedAt()) {
		assert.Equal(t, time.Date(2025, 12, 1, 8, 30, 0, 0, time.UTC), st1.GetLastUsedAt().AsTime())
	}
	// Owner must reference the user resource by Buildkite user UUID (not GraphQL global ID).
	if assert.NotNil(t, st1.GetIdentityId()) {
		assert.Equal(t, userResourceType.GetId(), st1.GetIdentityId().GetResourceType())
		assert.Equal(t, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", st1.GetIdentityId().GetResource())
	}
	if assert.NotNil(t, st1.GetCreatedById()) {
		assert.Equal(t, userResourceType.GetId(), st1.GetCreatedById().GetResourceType())
		assert.Equal(t, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", st1.GetCreatedById().GetResource())
	}

	profile1 := resourceSdk.GetProfile(tok1).AsMap()
	assert.Equal(t, "CI deploy token", profile1["description"])
	assert.Equal(t, "203.0.113.42", profile1["ip_address"])
	assert.Equal(t, "QXBpQWNjZXNzVG9rZW4tLS0x", profile1["graphql_id"])
	assert.Equal(t, []any{"READ_BUILDS", "WRITE_BUILDS", "GRAPHQL"}, profile1["scopes"])
	tok1Annos := annotations.Annotations(tok1.GetAnnotations())
	assert.True(t, tok1Annos.Contains(&v2.SkipEntitlementsAndGrants{}))

	// Page 2.
	page2, res2, err := builder.List(ctx, nil, resourceSdk.SyncOpAttrs{
		PageToken: pagination.Token{Token: res1.NextPageToken},
	})
	if !assert.NoError(t, err) || !assert.Len(t, page2, 2) || !assert.NotNil(t, res2) {
		t.FailNow()
	}
	assert.Empty(t, res2.NextPageToken)

	// Verify token 2 (no expiry, no last-used, no description, no IP).
	tok2 := page2[0]
	assert.Equal(t, "22222222-2222-2222-2222-222222222222", tok2.GetId().GetResource())
	assert.Equal(t, "22222222-2222-2222-2222-222222222222", tok2.GetDisplayName())
	assert.Empty(t, tok2.GetDescription())
	assert.Equal(t, time.Date(2025, 2, 20, 12, 0, 0, 0, time.UTC), resourceSdk.GetCreatedAt(tok2).AsTime())

	st2 := extractSecretTrait(t, tok2)
	assert.Nil(t, st2.GetExpiresAt())
	assert.Nil(t, st2.GetLastUsedAt())
	if assert.NotNil(t, st2.GetIdentityId()) {
		assert.Equal(t, userResourceType.GetId(), st2.GetIdentityId().GetResourceType())
		assert.Equal(t, "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", st2.GetIdentityId().GetResource())
	}

	profile2 := resourceSdk.GetProfile(tok2).AsMap()
	_, hasDesc := profile2["description"]
	_, hasIP := profile2["ip_address"]
	assert.False(t, hasDesc)
	assert.False(t, hasIP)
	assert.Equal(t, []any{"READ_ORGANIZATIONS"}, profile2["scopes"])

	// Verify token 3 (null owner, no expiry, last used set).
	tok3 := page2[1]
	st3 := extractSecretTrait(t, tok3)
	assert.Nil(t, st3.GetExpiresAt())
	if assert.NotNil(t, st3.GetLastUsedAt()) {
		assert.Equal(t, time.Date(2025, 4, 1, 9, 15, 30, 0, time.UTC), st3.GetLastUsedAt().AsTime())
	}
	assert.Nil(t, st3.GetIdentityId())
	assert.Nil(t, st3.GetCreatedById())

	// Verify requests sent to server.
	assert.Equal(t, []string{"", "cursor-page-1"}, seenCursors)
	assert.Equal(t, []string{"Bearer bkua_test_token", "Bearer bkua_test_token"}, seenAuthHeaders)
	assert.Equal(t, []string{"acme-corp", "acme-corp"}, seenSlugs)

	// Entitlements and Grants must be empty for read-only secret resources.
	ents, entRes, err := builder.Entitlements(ctx, tok1, resourceSdk.SyncOpAttrs{})
	assert.NoError(t, err)
	assert.Empty(t, ents)
	assert.Nil(t, entRes)

	grants, grantRes, err := builder.Grants(ctx, tok1, resourceSdk.SyncOpAttrs{})
	assert.NoError(t, err)
	assert.Empty(t, grants)
	assert.Nil(t, grantRes)
}

func TestAPIAccessTokenBuilder_PermissionDeniedAndErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		statusCode     int
		body           string
		wantCode       codes.Code
		wantErrContain string
	}{
		{
			name:           "HTTP 403 forbidden returns PermissionDenied",
			statusCode:     http.StatusForbidden,
			body:           `{"errors":[{"message":"You must be an organization administrator to view API access tokens"}]}`,
			wantCode:       codes.PermissionDenied,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 401 unauthorized returns Unauthenticated",
			statusCode:     http.StatusUnauthorized,
			body:           `{"errors":[{"message":"GraphQL API access is not enabled for this token"}]}`,
			wantCode:       codes.Unauthenticated,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 200 with GraphQL permission error returns PermissionDenied",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":null},"errors":[{"message":"You do not have permission to access apiAccessTokens","path":["organization","apiAccessTokens"]}]}`,
			wantCode:       codes.PermissionDenied,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 200 with GraphQL FORBIDDEN extension code returns PermissionDenied",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":null},"errors":[{"message":"Denied","extensions":{"code":"FORBIDDEN"}}]}`,
			wantCode:       codes.PermissionDenied,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 200 with null organization returns NotFound",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":null}}`,
			wantCode:       codes.NotFound,
			wantErrContain: "not found or not accessible via GraphQL API",
		},
		{
			name:           "HTTP 200 with null apiAccessTokens returns PermissionDenied",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":{"apiAccessTokens":null}}}`,
			wantCode:       codes.PermissionDenied,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 200 with null edges returns PermissionDenied",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":{"apiAccessTokens":{"pageInfo":{"hasNextPage":false,"endCursor":null},"edges":null}}}}`,
			wantCode:       codes.PermissionDenied,
			wantErrContain: "insufficient permissions to list organization API access tokens",
		},
		{
			name:           "HTTP 429 rate limited returns Unavailable",
			statusCode:     http.StatusTooManyRequests,
			body:           `{"errors":[{"message":"You have exceeded your per-user limit of 5000 complexity points."}]}`,
			wantCode:       codes.Unavailable,
			wantErrContain: "GraphQL request for organization API access tokens failed",
		},
		{
			name:           "HTTP 200 with GraphQL rate limit error returns Unavailable",
			statusCode:     http.StatusOK,
			body:           `{"errors":[{"message":"Your organization has exceeded the limit of 20000 complexity points. Please try again in 187 seconds."}]}`,
			wantCode:       codes.Unavailable,
			wantErrContain: "GraphQL error listing organization API access tokens",
		},
		{
			name:           "HTTP 200 with GraphQL TIMEOUT extension returns DeadlineExceeded",
			statusCode:     http.StatusOK,
			body:           `{"errors":[{"message":"Query execution failed","extensions":{"code":"TIMEOUT"}}]}`,
			wantCode:       codes.DeadlineExceeded,
			wantErrContain: "GraphQL error listing organization API access tokens",
		},
		{
			name:           "HTTP 200 with unrelated scope message stays Unknown",
			statusCode:     http.StatusOK,
			body:           `{"errors":[{"message":"Variable out of scope in query"}]}`,
			wantCode:       codes.Unknown,
			wantErrContain: "GraphQL error listing organization API access tokens",
		},
		{
			name:           "hasNextPage true without endCursor returns error",
			statusCode:     http.StatusOK,
			body:           `{"data":{"organization":{"apiAccessTokens":{"pageInfo":{"hasNextPage":true,"endCursor":null},"edges":[]}}}}`,
			wantCode:       codes.Unknown,
			wantErrContain: "more pages without an endCursor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			ctx := context.Background()
			gqlClient, err := newGraphQLClient(ctx, "bkua_limited_token", server.URL)
			if !assert.NoError(t, err) {
				t.FailNow()
			}
			defer func() {
				assert.NoError(t, gqlClient.Close())
			}()

			builder := newAPIAccessTokenBuilder(gqlClient, "acme-corp")
			resources, res, err := builder.List(ctx, nil, resourceSdk.SyncOpAttrs{})

			if !assert.Error(t, err) {
				t.FailNow()
			}
			assert.Nil(t, resources)
			assert.Nil(t, res)
			assert.Equal(t, tt.wantCode, status.Code(err))
			assert.Contains(t, err.Error(), tt.wantErrContain)
		})
	}
}

func TestAPIAccessTokenBuilder_CursorDidNotAdvance(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"organization": {
					"apiAccessTokens": {
						"pageInfo": {
							"hasNextPage": true,
							"endCursor": "stuck-cursor"
						},
						"edges": []
					}
				}
			}
		}`))
	}))
	defer server.Close()

	ctx := context.Background()
	gqlClient, err := newGraphQLClient(ctx, "bkua_test_token", server.URL)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	defer func() {
		assert.NoError(t, gqlClient.Close())
	}()

	builder := newAPIAccessTokenBuilder(gqlClient, "acme-corp")
	cursor := "stuck-cursor"
	_, _, err = builder.List(ctx, nil, resourceSdk.SyncOpAttrs{
		PageToken: pagination.Token{Token: cursor},
	})
	if !assert.Error(t, err) {
		t.FailNow()
	}
	assert.Contains(t, err.Error(), "cursor did not advance")
}

func TestConnector_OptInAPIAccessTokenSyncer(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dummyCred := "test-fixture-value"

	t.Run("default config excludes api_access_token so REST-only tokens keep working", func(t *testing.T) {
		t.Parallel()

		cb, _, err := New(ctx, &config.Buildkite{
			ApiToken:            dummyCred,
			Organization:        "acme-corp",
			SyncApiAccessTokens: false,
		}, nil)
		if !assert.NoError(t, err) {
			t.FailNow()
		}
		conn, ok := cb.(*Connector)
		if !assert.True(t, ok) {
			t.FailNow()
		}
		defer func() {
			assert.NoError(t, conn.Close())
		}()

		syncers := conn.ResourceSyncers(ctx)
		ids := make([]string, 0, len(syncers))
		for _, s := range syncers {
			ids = append(ids, s.ResourceType(ctx).GetId())
		}
		assert.Equal(t, []string{"user", "team"}, ids)
	})

	t.Run("sync-api-access-tokens flag registers api_access_token syncer", func(t *testing.T) {
		t.Parallel()

		cb, _, err := New(ctx, &config.Buildkite{
			ApiToken:            dummyCred,
			Organization:        "acme-corp",
			SyncApiAccessTokens: true,
		}, nil)
		if !assert.NoError(t, err) {
			t.FailNow()
		}
		conn, ok := cb.(*Connector)
		if !assert.True(t, ok) {
			t.FailNow()
		}
		defer func() {
			assert.NoError(t, conn.Close())
		}()

		syncers := conn.ResourceSyncers(ctx)
		ids := make([]string, 0, len(syncers))
		for _, s := range syncers {
			ids = append(ids, s.ResourceType(ctx).GetId())
		}
		assert.Equal(t, []string{"user", "team", "api_access_token"}, ids)
	})

	t.Run("explicit sync-resource-types opt-in registers api_access_token syncer", func(t *testing.T) {
		t.Parallel()

		cb, _, err := New(ctx, &config.Buildkite{
			ApiToken:            dummyCred,
			Organization:        "acme-corp",
			SyncApiAccessTokens: false,
		}, &cli.ConnectorOpts{
			SyncResourceTypeIDs: []string{"user", "api_access_token"},
		})
		if !assert.NoError(t, err) {
			t.FailNow()
		}
		conn, ok := cb.(*Connector)
		if !assert.True(t, ok) {
			t.FailNow()
		}
		defer func() {
			assert.NoError(t, conn.Close())
		}()

		syncers := conn.ResourceSyncers(ctx)
		ids := make([]string, 0, len(syncers))
		for _, s := range syncers {
			ids = append(ids, s.ResourceType(ctx).GetId())
		}
		assert.Equal(t, []string{"user", "team", "api_access_token"}, ids)
	})

	t.Run("default capabilities connector advertises api_access_token as opt-in secret type", func(t *testing.T) {
		t.Parallel()

		conn := &Connector{}
		syncers := conn.ResourceSyncers(ctx)

		var found *v2.ResourceType
		for _, s := range syncers {
			rt := s.ResourceType(ctx)
			if rt.GetId() == "api_access_token" {
				found = rt
				break
			}
		}
		if !assert.NotNil(t, found) {
			t.FailNow()
		}
		assert.Equal(t, []v2.ResourceType_Trait{v2.ResourceType_TRAIT_SECRET}, found.GetTraits())
		annos := annotations.Annotations(found.GetAnnotations())
		assert.True(t, annos.Contains(&v2.SkipEntitlementsAndGrants{}))
		assert.True(t, annos.Contains(&v2.OptInRequired{}))
	})
}

func TestConnector_Validate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	restServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"org-1","slug":"acme-corp","name":"Acme Corp"}`))
	}))
	t.Cleanup(restServer.Close)

	restClient, err := buildkite.NewOpts(
		buildkite.WithBaseURL(restServer.URL+"/"),
		buildkite.WithTokenAuth("test-fixture-value"),
	)
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	t.Run("REST-only connector skips GraphQL probe during Validate", func(t *testing.T) {
		t.Parallel()

		conn := &Connector{
			client: restClient,
			org:    "acme-corp",
		}
		_, err := conn.Validate(ctx)
		assert.NoError(t, err)
	})

	t.Run("opted-in connector succeeds Validate when GraphQL probe succeeds", func(t *testing.T) {
		t.Parallel()

		gqlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"organization":{"apiAccessTokens":{"pageInfo":{"hasNextPage":false,"endCursor":null},"edges":[]}}}}`))
		}))
		defer gqlServer.Close()

		gqlClient, err := newGraphQLClient(ctx, "test-fixture-value", gqlServer.URL)
		if !assert.NoError(t, err) {
			t.FailNow()
		}
		defer func() {
			assert.NoError(t, gqlClient.Close())
		}()

		conn := &Connector{
			client:              restClient,
			gqlClient:           gqlClient,
			org:                 "acme-corp",
			syncAPIAccessTokens: true,
		}
		_, err = conn.Validate(ctx)
		assert.NoError(t, err)
	})

	t.Run("opted-in connector fails Validate with PermissionDenied when GraphQL denies access", func(t *testing.T) {
		t.Parallel()

		gqlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":[{"message":"You must be an organization administrator"}]}`))
		}))
		defer gqlServer.Close()

		gqlClient, err := newGraphQLClient(ctx, "test-fixture-value", gqlServer.URL)
		if !assert.NoError(t, err) {
			t.FailNow()
		}
		defer func() {
			assert.NoError(t, gqlClient.Close())
		}()

		conn := &Connector{
			client:              restClient,
			gqlClient:           gqlClient,
			org:                 "acme-corp",
			syncAPIAccessTokens: true,
		}
		_, err = conn.Validate(ctx)
		if !assert.Error(t, err) {
			t.FailNow()
		}
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
		assert.Contains(t, err.Error(), "insufficient permissions to list organization API access tokens")
	})
}
