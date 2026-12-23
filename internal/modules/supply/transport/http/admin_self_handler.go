package supplyhttp

import (
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"

	"github.com/gin-gonic/gin"
)

// 本文件是后台为「自营」供应商代录的入口：供应商固定为自营，不能替外部供应商录入或修改。

func (h *AdminHandler) selfSupplier(c *gin.Context) (uint, uint, bool) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return 0, 0, false
	}
	supplier, err := h.service.SelfSupplier()
	if err != nil {
		respondError(c, err)
		return 0, 0, false
	}
	return supplier.ID, adminID, true
}

func (h *AdminHandler) SubmitSelfBatch(c *gin.Context) {
	supplierID, adminID, ok := h.selfSupplier(c)
	if !ok {
		return
	}
	input, ok := bindSubmit(c, supplierID, adminID)
	if !ok {
		return
	}
	result, err := h.service.SubmitBatch(input)
	respondSubmit(c, result, err)
}

func (h *AdminHandler) ImportSelfBatch(c *gin.Context) {
	supplierID, adminID, ok := h.selfSupplier(c)
	if !ok {
		return
	}
	input, ok := bindImport(c, supplierID, adminID)
	if !ok {
		return
	}
	result, err := h.service.ImportBatch(input)
	respondSubmit(c, result, err)
}

func (h *AdminHandler) UpdateSelfItem(c *gin.Context) {
	supplierID, _, ok := h.selfSupplier(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var input supplyapp.UpdateItemInput
	if !bindJSON(c, &input) {
		return
	}
	input.SupplierID = supplierID
	rowErrors, err := h.service.UpdateItem(id, input)
	respondUpdate(c, rowErrors, err)
}

func (h *AdminHandler) WithdrawSelfItem(c *gin.Context) {
	supplierID, _, ok := h.selfSupplier(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	respondDone(c, h.service.WithdrawItem(supplierID, id))
}

func (h *AdminHandler) UploadSelfProof(c *gin.Context) {
	supplierID, _, ok := h.selfSupplier(c)
	if !ok {
		return
	}
	uploadProof(c, func(content []byte) (uint, error) {
		return h.service.UploadProof(supplierID, content)
	})
}
