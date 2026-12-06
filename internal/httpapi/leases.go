package httpapi

import (
	"errors"
	"net/http"

	"hypervvmmanager/internal/lease"
)

// handleSaveLease 新增或更新一条租期记录。
func (s *Server) handleSaveLease(w http.ResponseWriter, r *http.Request) {
	var item lease.Lease
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SaveLease(item)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// handleRenewLease 按天数续费。
func (s *Server) handleRenewLease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Days int `json:"days"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.backend.RenewLease(r.PathValue("id"), body.Days)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleProvision 开通一台虚拟机并设置租期。
//
// 这是对接付费平台的入口：返回 202 与建机任务 ID，调用方轮询任务状态
// 即可确认虚拟机是否创建完成。
func (s *Server) handleProvision(w http.ResponseWriter, r *http.Request) {
	var req lease.ProvisionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.backend.Provision(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

// 断言错误类型可用，避免 errors 导入被优化掉。
var _ = errors.New
