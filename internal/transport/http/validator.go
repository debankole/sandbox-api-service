package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/mail"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/google/uuid"
	nethttpmiddleware "github.com/oapi-codegen/nethttp-middleware"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/transport/http/gen"
)

var registerFormats = sync.OnceFunc(func() {
	openapi3.DefineStringFormatValidator("uuid",
		openapi3.NewCallbackValidator(func(value string) error {
			_, err := uuid.Parse(value)
			return err
		}))
	openapi3.DefineStringFormatValidator("email",
		openapi3.NewCallbackValidator(func(value string) error {
			_, err := mail.ParseAddress(value)
			return err
		}))
})

// SpecValidator builds request-validation middleware from the OpenAPI spec.
func SpecValidator() (func(http.Handler) http.Handler, error) {
	registerFormats()

	swagger, err := gen.GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("load openapi spec: %w", err)
	}

	swagger.Servers = nil

	return nethttpmiddleware.OapiRequestValidatorWithOptions(swagger, &nethttpmiddleware.Options{
		Options: openapi3filter.Options{
			AuthenticationFunc: func(context.Context, *openapi3filter.AuthenticationInput) error {
				return nil
			},
		},
		ErrorHandlerWithOpts: func(_ context.Context, err error, w http.ResponseWriter, r *http.Request, _ nethttpmiddleware.ErrorHandlerOpts) {
			WriteError(w, r, fmt.Errorf("%w: %s", domain.ErrInvalidArgument, err.Error()))
		},
	}), nil
}
