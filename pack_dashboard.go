package main

import (
	"errors"
	"io"
	"net/http"
)

type packRequest struct {
	Pack     WorkflowPack `json:"pack"`
	Bindings PackBindings `json:"bindings,omitempty"`
	Revision string       `json:"revision,omitempty"`
}

func readPackRequest(w http.ResponseWriter, r *http.Request, dest any) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPackSize))
	if err != nil {
		return err
	}
	return strictJSON(data, dest)
}

func (d *dashboard) samplePack(w http.ResponseWriter, r *http.Request) {
	dashboardJSON(w, http.StatusOK, orderPack(r.URL.Query().Get("source") == "mysql"))
}

func (d *dashboard) exportPack(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Flow  string            `json:"flow"`
		Files map[string][]byte `json:"files,omitempty"`
	}
	if err := readPackRequest(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	pack, err := buildPack(cfg, d.path, input.Flow, input.Files)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, pack)
}

func (d *dashboard) previewPack(w http.ResponseWriter, r *http.Request) {
	var input packRequest
	if err := readPackRequest(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	_, plan, _, err := projectPack(input.Pack, cfg, d.path, input.Bindings)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, plan)
}

func (d *dashboard) importPack(w http.ResponseWriter, r *http.Request) {
	var input packRequest
	if err := readPackRequest(w, r, &input); err != nil || input.Revision == "" {
		if err == nil {
			err = errors.New("catalog revision is required")
		}
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	cfg, plan, err := applyPack(d.path, input.Revision, input.Pack, input.Bindings)
	switch {
	case errors.Is(err, errStaleCatalog):
		dashboardError(w, http.StatusConflict, err)
	case err != nil:
		dashboardError(w, http.StatusUnprocessableEntity, err)
	default:
		dashboardJSON(w, http.StatusOK, struct {
			dashboardConfig
			Flow string `json:"flow"`
		}{d.snapshot(cfg), plan.Flow})
	}
}

func (d *dashboard) history(w http.ResponseWriter, _ *http.Request) {
	runs, err := loadHistory(d.path + ".history.json")
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, runs)
}

func (d *dashboard) dependencies(w http.ResponseWriter, _ *http.Request) {
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, newCatalog(cfg, d.path).dependencies())
}
