package server

import (
	"context"
	"errors"

	"github.com/techdev-ortiz/zdl/internal/protocol"
	"github.com/techdev-ortiz/zdl/internal/store"
)

// enabledAccounts cuenta las cuentas de métodos encendidas.
func (s *Server) enabledAccounts() int {
	accounts, err := s.store.Accounts()
	if err != nil {
		return 0
	}
	n := 0
	for _, a := range accounts {
		if a.Enabled {
			n++
		}
	}
	return n
}

// currentLicense devuelve la licencia de la sesión abierta.
func (s *Server) currentLicense(st *sessionState) (store.License, bool) {
	if st.license == "" {
		return store.License{}, false
	}
	lic, err := s.store.LicenseByKey(st.license)
	if err != nil {
		return store.License{}, false
	}
	return lic, true
}

func (s *Server) handleJobStart(ctx context.Context, st *sessionState, payload []byte) (byte, []byte, error) {
	lic, ok := s.currentLicense(st)
	if !ok {
		return s.dispatchError(protocol.ErrCodeUnauthorized, "licencia no autorizada")
	}
	req, err := protocol.DecodeJobStart(payload)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, "petición de descarga inválida")
	}
	if req.Resume == "" {
		req.Resume = st.jobUID
	}

	plan, err := s.StartJob(ctx, lic, req)
	if err != nil {
		switch err {
		case ErrNoMethods:
			return s.dispatchError(protocol.ErrCodeNoMethods, "ningún método responde ahora mismo")
		case ErrBadLink:
			return s.dispatchError(protocol.ErrCodeBadRequest, "enlace no válido")
		}
		return s.dispatchError(protocol.ErrCodeBadRequest, err.Error())
	}
	st.jobUID = plan.UID
	return s.encodePlan(plan)
}

func (s *Server) handleJobReport(ctx context.Context, payload []byte) (byte, []byte, error) {
	report, err := protocol.DecodeJobReport(payload)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, "informe de descarga inválido")
	}
	plan, err := s.ReportJob(ctx, report)
	if err != nil {
		if err == store.ErrNotFound {
			return s.dispatchError(protocol.ErrCodeBadRequest, "trabajo desconocido")
		}
		if errors.Is(err, ErrNoMethods) {
			return s.dispatchError(protocol.ErrCodeNoMethods, "ningún método responde ahora mismo")
		}
		return s.dispatchError(protocol.ErrCodeBadRequest, err.Error())
	}
	return s.encodePlan(plan)
}

func (s *Server) handleJobCancelMsg(ctx context.Context, payload []byte) (byte, []byte, error) {
	uid, err := protocol.DecodeJobCancel(payload)
	if err != nil || uid == "" {
		return s.dispatchError(protocol.ErrCodeBadRequest, "cancelación inválida")
	}
	if err := s.CancelJob(ctx, uid); err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, "trabajo desconocido")
	}
	plan, err := s.planForUID(uid)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, err.Error())
	}
	return s.encodePlan(plan)
}

// handleJobSession abre otra vez la cuenta de un método y devuelve el plan
// con la sesión nueva. El cliente lo usa cuando la cookie ya no vale.
func (s *Server) handleJobSession(ctx context.Context, st *sessionState, payload []byte) (byte, []byte, error) {
	req, err := protocol.DecodeJobSessionRequest(payload)
	if err != nil || req.UID == "" || req.Method == "" {
		return s.dispatchError(protocol.ErrCodeBadRequest, "petición de sesión inválida")
	}
	job, err := s.store.JobByUID(req.UID)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, "trabajo desconocido")
	}
	lic, ok := s.currentLicense(st)
	if !ok || job.LicenseID != lic.ID {
		return s.dispatchError(protocol.ErrCodeUnauthorized, "licencia no autorizada")
	}

	rows, err := s.store.JobParts(job.ID)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, err.Error())
	}
	methodID := int64(0)
	for _, r := range rows {
		if r.Method == req.Method && r.MethodID != 0 {
			methodID = r.MethodID
			break
		}
	}
	if methodID == 0 {
		return s.dispatchError(protocol.ErrCodeBadRequest, "método desconocido para este trabajo")
	}
	acc, err := s.store.AccountByID(methodID)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, "cuenta del método no encontrada")
	}
	if _, err := s.openMethod(ctx, acc); err != nil {
		// El método ya no sirve: se marca en el plan y el cliente no espera.
		s.forgetSession(acc.ID)
		_ = s.store.AddEventIP(job.LicenseID, "metodo_caido", req.Method, job.UID, "")
		plan, perr := s.planFor(job)
		if perr != nil {
			return s.dispatchError(protocol.ErrCodeBadRequest, perr.Error())
		}
		markSessionDown(&plan, req.Method)
		return s.encodePlan(plan)
	}
	plan, err := s.planFor(job)
	if err != nil {
		return s.dispatchError(protocol.ErrCodeBadRequest, err.Error())
	}
	return s.encodePlan(plan)
}

// markSessionDown deja el plan marcado: ese método ya no sirve para el trabajo.
func markSessionDown(plan *protocol.JobPlan, method string) {
	plan.Message = "el método " + method + " ya no sirve; sus partes se publican en otro método"
	for i := range plan.Sessions {
		if plan.Sessions[i].Method == method {
			plan.Sessions[i].Cookie = ""
			plan.Sessions[i].Down = true
			return
		}
	}
	plan.Sessions = append(plan.Sessions, protocol.MethodSession{Method: method, Down: true})
}

func (s *Server) planForUID(uid string) (protocol.JobPlan, error) {
	job, err := s.store.JobByUID(uid)
	if err != nil {
		return protocol.JobPlan{}, err
	}
	return s.planFor(job)
}

func (s *Server) encodePlan(plan protocol.JobPlan) (byte, []byte, error) {
	body, err := protocol.EncodeJobPlan(plan)
	if err != nil {
		return 0, nil, err
	}
	return byte(protocol.KindJobPlan), body, nil
}

func (s *Server) dispatchError(code uint8, message string) (byte, []byte, error) {
	body, err := protocol.EncodeError(protocol.Error{Code: code, Message: message})
	if err != nil {
		return 0, nil, err
	}
	return byte(protocol.KindError), body, nil
}
