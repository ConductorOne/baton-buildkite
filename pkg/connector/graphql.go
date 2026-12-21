package connector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/uhttp"
	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
	"google.golang.org/grpc/codes"
)

const (
	defaultGraphQLEndpoint  = "https://graphql.buildkite.com/v1"
	apiAccessTokensPageSize = 100
)

const listOrgAPIAccessTokensQuery = `query ListOrganizationAPIAccessTokens($slug: ID!, $first: Int!, $after: String) {
  organization(slug: $slug) {
    apiAccessTokens(first: $first, after: $after) {
      pageInfo {
        hasNextPage
        endCursor
      }
      edges {
        node {
          id
          uuid
          description
          scopes
          createdAt
          expiresAt
          lastAccessedAt
          ipAddress
          owner {
            uuid
          }
        }
      }
    }
  }
}`

type graphQLClient struct {
	httpClient *uhttp.BaseHttpClient
	endpoint   *url.URL
	token      string
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLError struct {
	Message    string         `json:"message"`
	Path       []any          `json:"path,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

type graphQLErrorResponse struct {
	Errors []graphQLError `json:"errors,omitempty"`
	Msg    string         `json:"message,omitempty"`
}

func (e *graphQLErrorResponse) Message() string {
	if len(e.Errors) > 0 {
		msgs := make([]string, 0, len(e.Errors))
		for _, ge := range e.Errors {
			if ge.Message != "" {
				msgs = append(msgs, ge.Message)
			}
		}
		if len(msgs) > 0 {
			return strings.Join(msgs, "; ")
		}
	}
	return e.Msg
}

type graphQLPageInfo struct {
	HasNextPage bool    `json:"hasNextPage"`
	EndCursor   *string `json:"endCursor"`
}

type graphQLUser struct {
	UUID string `json:"uuid"`
}

type organizationAPIAccessToken struct {
	ID             string       `json:"id"`
	UUID           string       `json:"uuid"`
	Description    *string      `json:"description"`
	Scopes         []string     `json:"scopes"`
	CreatedAt      string       `json:"createdAt"`
	ExpiresAt      *string      `json:"expiresAt"`
	LastAccessedAt *string      `json:"lastAccessedAt"`
	IPAddress      *string      `json:"ipAddress"`
	Owner          *graphQLUser `json:"owner"`
}

type apiAccessTokensResponse struct {
	Data struct {
		Organization *struct {
			APIAccessTokens *struct {
				PageInfo graphQLPageInfo `json:"pageInfo"`
				Edges    []*struct {
					Node *organizationAPIAccessToken `json:"node"`
				} `json:"edges"`
			} `json:"apiAccessTokens"`
		} `json:"organization"`
	} `json:"data"`
	Errors []graphQLError `json:"errors,omitempty"`
}

func newGraphQLClient(ctx context.Context, token string, endpoint string) (*graphQLClient, error) {
	if endpoint == "" {
		endpoint = defaultGraphQLEndpoint
	}

	parsedURL, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("baton-buildkite: invalid GraphQL endpoint URL: %w", err)
	}

	httpClient, err := uhttp.NewClient(ctx, uhttp.WithLogger(true, ctxzap.Extract(ctx)))
	if err != nil {
		return nil, fmt.Errorf("baton-buildkite: failed to initialize HTTP client: %w", err)
	}

	wrapper, err := uhttp.NewBaseHttpClientWithContext(ctx, httpClient)
	if err != nil {
		return nil, fmt.Errorf("baton-buildkite: failed to initialize GraphQL HTTP wrapper: %w", err)
	}

	return &graphQLClient{
		httpClient: wrapper,
		endpoint:   parsedURL,
		token:      token,
	}, nil
}

func (c *graphQLClient) Close() error {
	if c.httpClient != nil && c.httpClient.HttpClient != nil {
		c.httpClient.HttpClient.CloseIdleConnections()
	}
	return nil
}

func (c *graphQLClient) ListOrganizationAPIAccessTokens(
	ctx context.Context,
	orgSlug string,
	after string,
	pageSize int,
) ([]organizationAPIAccessToken, string, *v2.RateLimitDescription, error) {
	if pageSize <= 0 {
		pageSize = apiAccessTokensPageSize
	}

	variables := map[string]any{
		"slug":  orgSlug,
		"first": pageSize,
	}
	if after != "" {
		variables["after"] = after
	}

	reqBody := graphQLRequest{
		Query:     listOrgAPIAccessTokensQuery,
		Variables: variables,
	}

	req, err := c.httpClient.NewRequest(
		ctx,
		http.MethodPost,
		c.endpoint,
		uhttp.WithJSONBody(reqBody),
		uhttp.WithAcceptJSONHeader(),
		uhttp.WithBearerToken(c.token),
	)
	if err != nil {
		return nil, "", nil, fmt.Errorf("baton-buildkite: failed to create GraphQL request: %w", err)
	}

	var gqlResp apiAccessTokensResponse
	var errResp graphQLErrorResponse
	var rateLimitData v2.RateLimitDescription

	resp, err := c.httpClient.Do(
		req,
		uhttp.WithJSONResponse(&gqlResp),
		uhttp.WithErrorResponse(&errResp),
		uhttp.WithRatelimitData(&rateLimitData),
	)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, "", &rateLimitData, fmt.Errorf("baton-buildkite: GraphQL request for organization API access tokens failed: %w", err)
	}

	if len(gqlResp.Errors) > 0 {
		code, msg := classifyGraphQLErrors(gqlResp.Errors)
		return nil, "", &rateLimitData, uhttp.WrapErrors(
			code,
			fmt.Sprintf("baton-buildkite: GraphQL error listing organization API access tokens: %s", msg),
		)
	}

	if gqlResp.Data.Organization == nil {
		return nil, "", &rateLimitData, uhttp.WrapErrors(
			codes.NotFound,
			fmt.Sprintf("baton-buildkite: organization %q not found or not accessible via GraphQL API", orgSlug),
		)
	}

	conn := gqlResp.Data.Organization.APIAccessTokens
	if conn == nil || conn.Edges == nil {
		return nil, "", &rateLimitData, uhttp.WrapErrors(
			codes.PermissionDenied,
			fmt.Sprintf("baton-buildkite: organization %q apiAccessTokens field returned null", orgSlug),
		)
	}

	tokens := make([]organizationAPIAccessToken, 0, len(conn.Edges))
	for _, edge := range conn.Edges {
		if edge == nil || edge.Node == nil {
			continue
		}
		tokens = append(tokens, *edge.Node)
	}

	nextCursor := ""
	if conn.PageInfo.HasNextPage {
		if conn.PageInfo.EndCursor == nil || *conn.PageInfo.EndCursor == "" {
			return nil, "", &rateLimitData, fmt.Errorf("baton-buildkite: GraphQL response indicated more pages without an endCursor")
		}
		if after != "" && *conn.PageInfo.EndCursor == after {
			return nil, "", &rateLimitData, fmt.Errorf("baton-buildkite: GraphQL pagination cursor did not advance")
		}
		nextCursor = *conn.PageInfo.EndCursor
	}

	return tokens, nextCursor, &rateLimitData, nil
}

func classifyGraphQLErrors(errs []graphQLError) (codes.Code, string) {
	msgs := make([]string, 0, len(errs))
	code := codes.Unknown

	for _, ge := range errs {
		if ge.Message != "" {
			msgs = append(msgs, ge.Message)
		}

		errCode := classifySingleGraphQLError(ge)
		code = mergeGraphQLErrorCode(code, errCode)
	}

	if len(msgs) == 0 {
		return code, "unknown GraphQL error"
	}
	return code, strings.Join(msgs, "; ")
}

func classifySingleGraphQLError(ge graphQLError) codes.Code {
	if extCode, ok := ge.Extensions["code"].(string); ok {
		switch strings.ToUpper(extCode) {
		case "UNAUTHENTICATED":
			return codes.Unauthenticated
		case "FORBIDDEN", "UNAUTHORIZED", "PERMISSION_DENIED", "ACCESS_DENIED":
			return codes.PermissionDenied
		case "RATE_LIMITED", "TOO_MANY_REQUESTS", "SERVICE_UNAVAILABLE", "INTERNAL_SERVER_ERROR":
			return codes.Unavailable
		case "TIMEOUT", "DEADLINE_EXCEEDED":
			return codes.DeadlineExceeded
		}
	}

	lower := strings.ToLower(ge.Message)
	switch {
	case strings.Contains(lower, "unauthenticated"),
		strings.Contains(lower, "invalid access token"),
		strings.Contains(lower, "invalid token"),
		strings.Contains(lower, "bad credentials"):
		return codes.Unauthenticated
	case strings.Contains(lower, "not authorized"),
		strings.Contains(lower, "unauthorized"),
		strings.Contains(lower, "forbidden"),
		strings.Contains(lower, "access denied"),
		strings.Contains(lower, "insufficient permission"),
		strings.Contains(lower, "do not have permission"),
		strings.Contains(lower, "missing required scope"),
		strings.Contains(lower, "missing scope"),
		strings.Contains(lower, "organization admin"),
		strings.Contains(lower, "graphql api access"):
		return codes.PermissionDenied
	case strings.Contains(lower, "timed out"),
		strings.Contains(lower, "timeout"):
		return codes.DeadlineExceeded
	case strings.Contains(lower, "rate limit"),
		strings.Contains(lower, "exceeded your per-user limit"),
		strings.Contains(lower, "exceeded the limit"),
		strings.Contains(lower, "too many requests"),
		strings.Contains(lower, "temporarily unavailable"),
		strings.Contains(lower, "service unavailable"),
		strings.Contains(lower, "internal server error"),
		strings.Contains(lower, "try again"):
		return codes.Unavailable
	default:
		return codes.Unknown
	}
}

func mergeGraphQLErrorCode(current, next codes.Code) codes.Code {
	if next == codes.Unknown {
		return current
	}
	if current == codes.Unknown {
		return next
	}
	// Prefer auth failures over generic/transient codes when mixed in one response.
	if current == codes.Unauthenticated || next == codes.Unauthenticated {
		return codes.Unauthenticated
	}
	if current == codes.PermissionDenied || next == codes.PermissionDenied {
		return codes.PermissionDenied
	}
	return current
}
