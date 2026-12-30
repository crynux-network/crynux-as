package tools

import (
	"crynux_as/service"
	"github.com/gin-gonic/gin"
)

func WriteAPIError(c *gin.Context, status int, failure *service.APIError, extra gin.H) {
	if extra == nil {
		extra = gin.H{}
	}
	extra["error"] = failure
	c.JSON(status, extra)
}
