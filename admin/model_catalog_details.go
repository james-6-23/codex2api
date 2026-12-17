package admin

import (
	"net/http"

	"github.com/codex2api/proxy"
	"github.com/gin-gonic/gin"
)

func (h *Handler) ModelCatalogObservations(c *gin.Context) {
	result, err := proxy.CatalogObservations(c.Request.Context(), h.db, h.store.Accounts())
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
