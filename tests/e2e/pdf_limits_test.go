package e2e

import (
	"net/http"
	"strings"
	"testing"

	sharedInfrastructure "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure"
	"github.com/stretchr/testify/require"
)

// postPDFRaw sends a raw or JSON body to the PDF endpoint with a valid token.
func postPDFRaw(t *testing.T, args RawRequestArgs) RawJSONResult {
	t.Helper()

	authHeader := "Bearer " + authToken(t)
	args.Method = http.MethodPost
	args.Path = "/api/v1/pdf"
	args.AuthHeader = &authHeader
	if args.Client == nil {
		args.Client = &http.Client{}
	}

	return getRawJSONResponse(t, args)
}

// TestPDFBodyTooLarge asserts that the raw JSON body limit runs before decoding.
func TestPDFBodyTooLarge(t *testing.T) {
	env := sharedInfrastructure.GetEnvironment()
	body := []byte(strings.Repeat("a", int(env.MaxPDFJSONBodyBytes)+1))

	result := postPDFRaw(t, RawRequestArgs{RawBody: body})
	require.Equal(t, http.StatusRequestEntityTooLarge, result.StatusCode)
	require.Equal(t, "Request body is too large", result.Payload["message"])
}

// TestPDFHTMLTooLarge asserts that the combined BodyHTML limit returns 413.
func TestPDFHTMLTooLarge(t *testing.T) {
	env := sharedInfrastructure.GetEnvironment()
	payload := newValidPDFPayload()
	payload["items"] = []any{map[string]any{
		"bodyHTML": strings.Repeat("a", int(env.MaxPDFHTMLBytes)+1),
	}}

	result := postPDFRaw(t, RawRequestArgs{Body: payload})
	require.Equal(t, http.StatusRequestEntityTooLarge, result.StatusCode)
	require.Equal(t, "Request HTML is too large", result.Payload["message"])
}

// validationErrorForFieldArgs holds the arguments for requireValidationErrorForField.
type validationErrorForFieldArgs struct {
	Payload map[string]any
	Field   string
}

// requireValidationErrorForField asserts that the validation response names the expected field.
func requireValidationErrorForField(t *testing.T, args validationErrorForFieldArgs) {
	t.Helper()

	rawErrors, ok := args.Payload["errors"].([]any)
	require.True(t, ok, "validation response must include an errors array")

	for _, rawError := range rawErrors {
		if message, ok := rawError.(string); ok && strings.Contains(message, args.Field) {
			return
		}
	}

	t.Fatalf("validation errors do not mention field %q: %v", args.Field, rawErrors)
}

// TestPDFItemCountLimits asserts that empty and oversized item lists are rejected for the Items field.
func TestPDFItemCountLimits(t *testing.T) {
	t.Run("empty item list", func(t *testing.T) {
		payload := newValidPDFPayload()
		payload["items"] = []any{}

		result := postPDFRaw(t, RawRequestArgs{Body: payload})
		require.Equal(t, http.StatusBadRequest, result.StatusCode)
		require.Equal(t, "Validation failed", result.Payload["message"])
		requireValidationErrorForField(t, validationErrorForFieldArgs{
			Payload: result.Payload,
			Field:   "Items",
		})
	})

	t.Run("too many items", func(t *testing.T) {
		const maxPDFItems = 20
		items := make([]any, 0, maxPDFItems+1)
		for range maxPDFItems + 1 {
			items = append(items, map[string]any{"bodyHTML": "<p>x</p>"})
		}

		payload := newValidPDFPayload()
		payload["items"] = items

		result := postPDFRaw(t, RawRequestArgs{Body: payload})
		require.Equal(t, http.StatusBadRequest, result.StatusCode)
		require.Equal(t, "Validation failed", result.Payload["message"])
		requireValidationErrorForField(t, validationErrorForFieldArgs{
			Payload: result.Payload,
			Field:   "Items",
		})
	})
}
