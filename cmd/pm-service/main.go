// Command pm-service is the Portal Master backend of ALIR.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"alir.local/pm-service/internal/acctdetermination"
	"alir.local/pm-service/internal/agendatype"
	"alir.local/pm-service/internal/approvalrule"
	"alir.local/pm-service/internal/approvalsetting"
	"alir.local/pm-service/internal/archiveclass"
	"alir.local/pm-service/internal/archivesource"
	"alir.local/pm-service/internal/attendance"
	"alir.local/pm-service/internal/bank"
	"alir.local/pm-service/internal/bankstatementprofile"
	"alir.local/pm-service/internal/building"
	"alir.local/pm-service/internal/calendargroup"
	"alir.local/pm-service/internal/calendarsource"
	"alir.local/pm-service/internal/changereason"
	"alir.local/pm-service/internal/chargecode"
	"alir.local/pm-service/internal/city"
	"alir.local/pm-service/internal/coa"
	"alir.local/pm-service/internal/coatemplate"
	"alir.local/pm-service/internal/commodity"
	"alir.local/pm-service/internal/companyaccount"
	"alir.local/pm-service/internal/companyprofile"
	"alir.local/pm-service/internal/containertype"
	"alir.local/pm-service/internal/country"
	"alir.local/pm-service/internal/currency"
	"alir.local/pm-service/internal/customflow"
	"alir.local/pm-service/internal/delegation"
	"alir.local/pm-service/internal/dimension"
	"alir.local/pm-service/internal/documenttype"
	"alir.local/pm-service/internal/educationlevel"
	"alir.local/pm-service/internal/employee"
	"alir.local/pm-service/internal/employeedoctype"
	"alir.local/pm-service/internal/employeeservice"
	"alir.local/pm-service/internal/employmentstatus"
	"alir.local/pm-service/internal/exchangerate"
	"alir.local/pm-service/internal/formsetting"
	"alir.local/pm-service/internal/grade"
	"alir.local/pm-service/internal/holiday"
	"alir.local/pm-service/internal/incoterm"
	"alir.local/pm-service/internal/jabatan"
	"alir.local/pm-service/internal/knowledgecategory"
	"alir.local/pm-service/internal/legalentity"
	"alir.local/pm-service/internal/location"
	"alir.local/pm-service/internal/meetingroom"
	"alir.local/pm-service/internal/numbering"
	"alir.local/pm-service/internal/orgctx"
	"alir.local/pm-service/internal/orglevel"
	"alir.local/pm-service/internal/orgunit"
	"alir.local/pm-service/internal/packaging"
	"alir.local/pm-service/internal/partner"
	"alir.local/pm-service/internal/paymentterm"
	"alir.local/pm-service/internal/phone"
	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/config"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/httpx/reqid"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/tenant"
	"alir.local/pm-service/internal/position"
	"alir.local/pm-service/internal/project"
	"alir.local/pm-service/internal/protection"
	"alir.local/pm-service/internal/receptionpost"
	"alir.local/pm-service/internal/retention"
	"alir.local/pm-service/internal/roomamenity"
	"alir.local/pm-service/internal/salesperson"
	"alir.local/pm-service/internal/securitylevel"
	"alir.local/pm-service/internal/servicetype"
	"alir.local/pm-service/internal/sysparam"
	"alir.local/pm-service/internal/taxregistration"
	"alir.local/pm-service/internal/taxtype"
	"alir.local/pm-service/internal/ticketsupport"
	"alir.local/pm-service/internal/unitreceiver"
	"alir.local/pm-service/internal/unittype"
	"alir.local/pm-service/internal/uom"
	"alir.local/pm-service/internal/visitortype"
	"alir.local/pm-service/internal/visitpurpose"
	"alir.local/pm-service/internal/workcalendar"
	"alir.local/pm-service/internal/worklocation"
	"alir.local/pm-service/internal/workshift"
)

func main() {
	if err := run(); err != nil {
		slog.Error("pm-service stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel))
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	if err := db.RequireRLS(ctx); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_ = httpx.JSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Pool.Ping(r.Context()); err != nil {
			_ = httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
			return
		}
		_ = httpx.JSON(w, 200, map[string]string{"status": "ready"})
	})

	codes, events := codeprefix.Postgres{DB: db}, outbox.Writer{DB: db}
	orglevel.Routes(mux, &orglevel.Service{Repo: orglevel.PostgresRepo{DB: db}, Tx: db, Codes: codes, Events: events})
	unittype.Routes(mux, &unittype.Service{Repo: unittype.PostgresRepo{DB: db}, Tx: db, Codes: codes, Events: events})
	orgunit.Routes(mux, &orgunit.Service{Repo: orgunit.PostgresRepo{DB: db}, Tx: db, Codes: codes, Events: events})
	master.CountRoutes(mux, db)
	master.Routes(mux, "/pm/masters/grades", grade.New(db))
	master.Routes(mux, "/pm/masters/jabatan", jabatan.New(db))
	master.Routes(mux, "/pm/masters/positions", position.New(db))
	master.Routes(mux, "/pm/masters/approval-rules", approvalrule.New(db))
	master.Routes(mux, "/pm/masters/delegations", delegation.New(db))
	master.Routes(mux, "/pm/masters/custom-flows", customflow.New(db))
	master.Routes(mux, "/pm/masters/employment-status", employmentstatus.New(db))
	// Employee Management: Lokasi Kerja and Alasan Perubahan (employees' records are kept by ALIR_EM_SERVICE).
	master.Routes(mux, "/pm/masters/work-locations", worklocation.New(db))
	master.Routes(mux, "/pm/masters/change-reasons", changereason.New(db))
	master.Routes(mux, "/pm/masters/employee-document-types", employeedoctype.New(db))
	// Employee Self Service: the catalog of services and the HR teams that work them (requests in ALIR_ESS_SERVICE).
	master.Routes(mux, "/pm/masters/employee-service-types", employeeservice.New(db))
	master.Routes(mux, "/pm/masters/employee-service-teams", employeeservice.NewTeams(db))
	master.Routes(mux, "/pm/masters/ticket-categories", ticketsupport.NewCategories(db))
	master.Routes(mux, "/pm/masters/ticket-priorities", ticketsupport.NewPriorities(db))
	master.Routes(mux, "/pm/masters/ticket-teams", ticketsupport.NewTeams(db))
	master.Routes(mux, "/pm/masters/ticket-resolutions", ticketsupport.NewResolutions(db))
	ticketsupport.ReadRoutes(mux, db)
	// Project Management: what a project starts with (projects in ALIR_PROJECT_SERVICE).
	master.Routes(mux, "/pm/masters/project-types", project.NewTypes(db))
	master.Routes(mux, "/pm/masters/project-statuses", project.NewStatuses(db))
	master.Routes(mux, "/pm/masters/project-templates", project.NewTemplates(db))
	project.ReadRoutes(mux, db)
	// Absensi: schedules, what a day counts as, leave (schedules and attendance in ALIR_ATTENDANCE_SERVICE); Shift Kerja below.
	master.Routes(mux, "/pm/masters/work-patterns", attendance.NewPatterns(db))
	master.Routes(mux, "/pm/masters/attendance-codes", attendance.NewCodes(db))
	master.Routes(mux, "/pm/masters/leave-types", attendance.NewLeaves(db))
	master.Routes(mux, "/pm/masters/overtime-rules", attendance.NewOvertimes(db))
	master.Routes(mux, "/pm/masters/attendance-locations", attendance.NewLocations(db))
	attendance.ReadRoutes(mux, db)
	master.Routes(mux, "/pm/masters/education-levels", educationlevel.New(db))
	master.Routes(mux, "/pm/masters/work-shifts", workshift.New(db))
	master.Routes(mux, "/pm/masters/banks", bank.New(db))
	master.Routes(mux, "/pm/masters/company-profiles", companyprofile.New(db))
	companyprofile.PrintRoutes(mux, db)
	master.Routes(mux, "/pm/masters/system-parameters", sysparam.New(db))
	sysparam.ReadRoutes(mux, db)
	formsetting.Routes(mux, db)
	approvalsetting.Routes(mux, db)
	master.Routes(mux, "/pm/masters/accounts", coa.New(db))
	// Accounting foundation: Template COA (global) and applying it, Badan Hukum, Tempat Kegiatan Usaha, Dimensi, Nilai
	// Dimensi, Penentuan Akun (the books live in ALIR_ACCOUNTING_SERVICE).
	master.Routes(mux, "/pm/masters/coa-templates", coatemplate.New(db))
	master.Routes(mux, "/pm/masters/coa-template-accounts", coatemplate.NewAccounts(db))
	coatemplate.ApplyRoutes(mux, db)
	master.Routes(mux, "/pm/masters/legal-entities", legalentity.New(db))
	legalentity.BooksRoutes(mux, db)
	master.Routes(mux, "/pm/masters/tax-registrations", taxregistration.New(db))
	master.Routes(mux, "/pm/masters/dimensions", dimension.New(db))
	master.Routes(mux, "/pm/masters/dimension-values", dimension.NewValues(db))
	master.Routes(mux, "/pm/masters/account-determinations", acctdetermination.New(db))
	master.Routes(mux, "/pm/masters/bank-statement-profiles", bankstatementprofile.New(db))
	// Keuangan & Pajak, Geografi & Lokasi (reference masters every module shares)
	master.Routes(mux, "/pm/masters/currencies", currency.New(db))
	master.Routes(mux, "/pm/masters/countries", country.New(db))
	master.Routes(mux, "/pm/masters/cities", city.New(db))
	master.Routes(mux, "/pm/masters/payment-terms", paymentterm.New(db))
	taxtype.Routes(mux, "/pm/masters/tax-types", db)
	// Mitra Bisnis
	master.Routes(mux, "/pm/masters/sales-persons", salesperson.New(db))
	master.Routes(mux, "/pm/masters/business-partners", partner.New(db))
	// Logistik & Pengiriman, and the ports of Geografi & Lokasi
	master.Routes(mux, "/pm/masters/ports", location.New(db))
	// Meeting Room: buildings (Geografi & Lokasi), amenities and rooms; bookings live in ALIR_MR_SERVICE.
	master.Routes(mux, "/pm/masters/buildings", building.New(db))
	master.Routes(mux, "/pm/masters/room-amenities", roomamenity.New(db))
	master.Routes(mux, "/pm/masters/meeting-rooms", meetingroom.New(db))
	// Kalender Perusahaan: holidays, working calendars per unit and agenda types; events live in ALIR_CALENDAR_SERVICE.
	master.Routes(mux, "/pm/masters/holidays", holiday.New(db))
	master.Routes(mux, "/pm/masters/work-calendars", workcalendar.New(db))
	master.Routes(mux, "/pm/masters/agenda-types", agendatype.New(db))
	workcalendar.ReadRoutes(mux, db)
	agendatype.ReadRoutes(mux, db)
	// e-Arsip: Jadwal Retensi, Tingkat Kerahasiaan, Kategori Perlindungan, Klasifikasi Arsip (and what applies to each
	// class, read by every signed-in user).
	master.Routes(mux, "/pm/masters/retention-schedules", retention.New(db))
	master.Routes(mux, "/pm/masters/security-levels", securitylevel.New(db))
	master.Routes(mux, "/pm/masters/protection-categories", protection.New(db))
	master.Routes(mux, "/pm/masters/archive-classes", archiveclass.New(db))
	archiveclass.ReadRoutes(mux, db)
	master.Routes(mux, "/pm/masters/archive-sources", archivesource.NewSources(db))
	master.Routes(mux, "/pm/masters/archive-source-maps", archivesource.NewMaps(db))
	archivesource.ReadRoutes(mux, db)
	master.Routes(mux, "/pm/masters/calendar-groups", calendargroup.New(db))
	// Sumber Kalender (global): the modules whose feeds the calendar shows (Meeting Room, later Cuti, Proyek, Sales).
	master.Routes(mux, "/pm/masters/calendar-sources", calendarsource.New(db))
	calendarsource.ReadRoutes(mux, db)
	// e-Knowledge: Kategori Pengetahuan (global; read by every signed-in user too); documents and FAQ live in ALIR_KNOWLEDGE_SERVICE.
	master.Routes(mux, "/pm/masters/knowledge-categories", knowledgecategory.New(db))
	knowledgecategory.ReadRoutes(mux, db)
	// Buku Tamu: Jenis Tamu, Tujuan Kunjungan, Pos Penerimaan, Penerima Tamu Unit (read by every signed-in user too);
	// visits live in ALIR_MVISIT_SERVICE.
	master.Routes(mux, "/pm/masters/visitor-types", visitortype.New(db))
	master.Routes(mux, "/pm/masters/visit-purposes", visitpurpose.New(db))
	master.Routes(mux, "/pm/masters/reception-posts", receptionpost.New(db))
	master.Routes(mux, "/pm/masters/unit-receivers", unitreceiver.New(db))
	visitortype.ReadRoutes(mux, db)
	visitpurpose.ReadRoutes(mux, db)
	receptionpost.ReadRoutes(mux, db)
	unitreceiver.ReadRoutes(mux, db)
	// Phone Extension: Sistem Telepon, Nomor Ekstensi (with its history), Kontak Layanan, Pengecualian Direktori, Alias
	// Unit; favourites and correction reports live in ALIR_PHONE_SERVICE.
	master.Routes(mux, "/pm/masters/phone-systems", phone.NewSystems(db))
	master.Routes(mux, "/pm/masters/phone-extensions", phone.NewExtensions(db))
	master.Routes(mux, "/pm/masters/service-contacts", phone.NewServiceContacts(db))
	master.Routes(mux, "/pm/masters/directory-exceptions", phone.NewExceptions(db))
	master.Routes(mux, "/pm/masters/unit-aliases", phone.NewUnitAliases(db))
	phone.HistoryRoutes(mux, db)
	phone.DirectoryRoutes(mux, db)
	phone.ReviewRoutes(mux, db)
	phone.ApprovalRoutes(mux, db)
	phone.QualityRoutes(mux, db)
	phone.ScopeRoutes(mux, db)
	phone.PbxRoutes(mux, db)
	orgctx.Routes(mux, db) // where the caller stands in the organisation (units, heads, scope, groups)
	master.Routes(mux, "/pm/masters/incoterms", incoterm.New(db))
	master.Routes(mux, "/pm/masters/containers", containertype.New(db))
	master.Routes(mux, "/pm/masters/packagings", packaging.New(db))
	master.Routes(mux, "/pm/masters/uoms", uom.New(db))
	master.Routes(mux, "/pm/masters/commodities", commodity.New(db))
	master.Routes(mux, "/pm/masters/service-types", servicetype.New(db))
	// Keuangan & Pajak: rates, charges, the company's accounts; Dokumen
	exchangerate.Routes(mux, "/pm/masters/exchange-rates", db)
	// Pengaturan Sistem
	numbering.Routes(mux, "/pm/masters/numbering", db)
	master.Routes(mux, "/pm/masters/charges", chargecode.New(db))
	master.Routes(mux, "/pm/masters/company-bank-accounts", companyaccount.New(db))
	master.Routes(mux, "/pm/masters/document-types", documenttype.New(db))
	master.Routes(mux, "/pm/masters/employees", employee.New(db))

	// Who calls: the access token of the Authentication service; a default user only when chosen explicitly.
	caller := (&access.JWT{JWKSURL: cfg.JWKSURL, Issuer: cfg.AuthIssuer, Client: &http.Client{Timeout: 5 * time.Second}}).Middleware
	if cfg.AuthMode == "default-user" {
		slog.Warn("PM_AUTH_MODE=default-user: every request has full access (development only)")
		caller = access.DefaultUser(cfg.DefaultUserID, cfg.DefaultUser, cfg.DefaultTenantID)
	}
	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: httpx.Chain(mux, reqid.Middleware, httpx.Gzip, httpx.Recover, httpx.Logging, httpx.JSONErrors, caller,
			db.TenantScope(access.TenantOf), (&tenant.Provisioner{DB: db}).Middleware),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		slog.Info("pm-service listening", "port", cfg.Port, "auth_mode", cfg.AuthMode, "jwks", cfg.JWKSURL)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shut)
	}
	return nil
}
