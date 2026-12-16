package routes

import (
	"encoding/json"
	"net/http"
)

var ResponsePaylod struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func HealthCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		ResponsePaylod.Success = false
		ResponsePaylod.Message = "Method not allowed"
		json.NewEncoder(w).Encode(ResponsePaylod)
		return
	}

	ResponsePaylod.Success = true
	ResponsePaylod.Message = "Condition healthy"
	json.NewEncoder(w).Encode(ResponsePaylod)
}
