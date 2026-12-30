package llm

import (
	"crynux_as/api/tools"
	"crynux_as/service"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

func writeModelNotReadyError(c *gin.Context, extra gin.H) {
	tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("model_not_ready"), extra)
}

func writeRequestBodyReadError(c *gin.Context, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		tools.WriteAPIError(c, http.StatusRequestEntityTooLarge, service.RequestError("request_too_large"), nil)
		return
	}
	tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_request_body"), nil)
}

func writeServerError(c *gin.Context) {
	tools.WriteAPIError(c, http.StatusInternalServerError, service.RequestError("internal_server_error"), nil)
}
