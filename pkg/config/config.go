package config

import (
	"github.com/conductorone/baton-sdk/pkg/field"
)

var (
	accessTokenField = field.StringField(
		"api-token",
		field.WithDisplayName("API token"),
		field.WithDescription("API token to authenticate buildkite"),
		field.WithIsSecret(true),
		field.WithRequired(true),
	)

	orgField = field.StringField(
		"organization",
		field.WithDisplayName("Organization"),
		field.WithDescription("Buildkite Organization"),
		field.WithRequired(true),
	)

	syncAPIAccessTokensField = field.BoolField(
		"sync-api-access-tokens",
		field.WithDisplayName("Sync API access tokens"),
		field.WithDescription("Sync organization API access tokens via the Buildkite GraphQL API (requires GraphQL API access and organization administrator privileges)"),
		field.WithDefaultValue(false),
	)
)

//go:generate go run ./gen
var Config = field.NewConfiguration(
	[]field.SchemaField{
		accessTokenField,
		orgField,
		syncAPIAccessTokensField,
	},
	field.WithConnectorDisplayName("Buildkite v2"),
	field.WithHelpUrl("/docs/baton/buildkite-v2"),
	field.WithIconUrl("/static/app-icons/buildkite.svg"),
)
