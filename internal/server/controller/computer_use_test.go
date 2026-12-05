package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/services/computer"
)

func TestComputerUseStatusConfigAndDoctorHTTP(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	t.Setenv("SLIMEBOT_CUA_DRIVER_CMD", "")
	t.Setenv("PATH", t.TempDir())
	service := computer.NewService()
	t.Cleanup(service.Close)
	h := &HTTPController{computer: service}
	request := func(method, path, body string, handler func(WebContext), status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/computer-use/"+path, strings.NewReader(body))
		res := httptest.NewRecorder()
		handler(NewChiContext(res, req))
		if res.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		return res
	}
	request(http.MethodPut, "config", `{`, h.UpdateComputerUseConfig, http.StatusBadRequest)
	saved := request(http.MethodPut, "config", `{"maxElements":350,"telemetry":true}`, h.UpdateComputerUseConfig, http.StatusOK)
	if strings.Contains(saved.Body.String(), `"maxElements"`) {
		t.Fatalf("saved config contains the legacy element limit: %s", saved.Body.String())
	}
	request(http.MethodPost, "install", `{"version":"../bad"}`, h.InstallComputerDriver, http.StatusBadRequest)
	request(http.MethodPost, "install", `{`, h.InstallComputerDriver, http.StatusBadRequest)
	request(http.MethodPost, "cancel", "", h.CancelComputerDriver, http.StatusAccepted)
	request(http.MethodDelete, "driver", "", h.UninstallComputerDriver, http.StatusNoContent)
	res := request(http.MethodGet, "status", "", h.ComputerUseStatus, http.StatusOK)
	var status computer.Status
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil || status.Installed ||
		!status.Config.Telemetry || !status.Config.NoOverlay || strings.Contains(res.Body.String(), `"maxElements"`) {
		t.Fatalf("persisted status: %+v, %v", status, err)
	}
	res = request(http.MethodPost, "doctor", "", h.DoctorComputerUse, http.StatusOK)
	var doctor computer.DoctorReport
	if err := json.Unmarshal(res.Body.Bytes(), &doctor); err != nil || doctor.OK || len(doctor.Checks) != 4 ||
		doctor.Checks[0].Status != "fail" || doctor.Checks[0].Hint == "" {
		t.Fatalf("doctor: %+v, %v", doctor, err)
	}
}
