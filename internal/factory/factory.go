package factory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/config"
	"github.com/bhavikachhabra/mr-store-manager/internal/crypto"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/housekeeping"
	"github.com/bhavikachhabra/mr-store-manager/internal/idempotency"
	"github.com/bhavikachhabra/mr-store-manager/internal/obs"
	"github.com/bhavikachhabra/mr-store-manager/internal/platform"
	"github.com/bhavikachhabra/mr-store-manager/internal/platform/companies"
	"github.com/bhavikachhabra/mr-store-manager/internal/store"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/approvals"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/bom"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/catalog"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/production"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/reports"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/stocktake"
	storesync "github.com/bhavikachhabra/mr-store-manager/internal/store/sync"
)

type Factory struct {
	cfg              *config.Config
	log              *slog.Logger
	db               *db.Client
	metrics          *obs.Metrics
	cryptoMgr        *crypto.Manager
	jwtSvc           *auth.JWTService
	bootstrapAdminID uuid.UUID

	auditRepo  *audit.Repository
	auditSvc   *audit.Service
	auditHdlr  *audit.Handler
	deviceRepo *auth.DeviceRepository
	sessionSvc *auth.SessionService
	passSvc    *auth.PasswordService

	idemStore       idempotency.Store
	authHdlr        *auth.Handler
	platformDevHdlr *platform.DeviceHandler
	adminRepo       *platform.AdminRepository
	adminSvc        *platform.AdminService
	adminHdlr       *platform.AdminHandler
	catRefRepo      *catalog.RefRepository
	catRefSvc       *catalog.RefService
	catRefHdlr      *catalog.RefHandler
	catItemRepo     *catalog.ItemRepository
	catItemSvc      *catalog.ItemService
	catItemHdlr     *catalog.ItemHandler
	ledgerRepo      *ledger.Repository
	ledgerSvc       *ledger.Service
	ledgerHdlr      *ledger.Handler
	notifRepo       *notifications.Repository
	notifSvc        *notifications.Service
	notifHdlr       *notifications.Handler
	approvalsRepo   *approvals.Repository
	approvalsSvc    *approvals.Service
	approvalsHdlr   *approvals.Handler
	stockTakeRepo   *stocktake.Repository
	stockTakeSvc    *stocktake.Service
	stockTakeHdlr   *stocktake.Handler
	bomRepo         *bom.Repository
	bomSvc          *bom.Service
	bomHdlr         *bom.Handler
	productionRepo  *production.Repository
	productionSvc   *production.Service
	productionHdlr  *production.Handler
	reportsRepo     *reports.Repository
	reportsSvc      *reports.Service
	reportsHdlr     *reports.Handler
	syncRepo        *storesync.Repository
	syncSvc         *storesync.Service
	syncHdlr        *storesync.Handler
	syncWorker      *storesync.WorkerPool
	pushWorker      *notifications.PushWorker
	cleanupWorker   *housekeeping.CleanupWorker
	bulkWorker      *store.BulkSetupWorker

	ledgerExportWorker *ledger.ExportWorker

	companyRepo        *companies.Repository
	companySvc         *companies.Service
	companyHdlr        *companies.Handler
	billingInvRepo     *billing.InvoiceRepository
	billingPayRepo     *billing.PaymentRepository
	billingCouponSvc   *billing.CouponService
	billingCouponRepo  *billing.CouponRepository
	billingPaySvc      *billing.PaymentService
	razorpayWebhookSvc *billing.RazorpayWebhookService
	billingPlanRepo    *billing.PlanRepository
	billingSubRepo     *billing.SubscriptionRepository
	billingSvc         *billing.Service
	billingHdlr        *billing.Handler

	worker       *billing.ExpiryWorker
	workerOnce   sync.Once
	workerCancel context.CancelFunc
	storeRepo    *store.Repository
	storeSvc     *store.Service
	storeHdlr    *store.Handler

	routerOnce sync.Once
	router     chi.Router
	closeOnce  sync.Once
}

func New(ctx context.Context) (*Factory, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	log := slog.Default()
	dbClient, err := db.NewClient(ctx, cfg.DB, log)
	if err != nil {
		return nil, fmt.Errorf("db client: %w", err)
	}
	if err := verifySchema(ctx, dbClient); err != nil {
		dbClient.Close()
		return nil, err
	}
	cm, err := crypto.NewManager(
		cfg.Encryption.MasterKey,
		cfg.Encryption.HMACKey,
		uuid.MustParse(cfg.Encryption.KeyID),
	)
	if err != nil {
		dbClient.Close()
		return nil, fmt.Errorf("crypto manager: %w", err)
	}
	bootstrapID, err := platform.EnsureBootstrapAdmin(ctx, dbClient, cm, bootstrapConfig())
	if err != nil {
		if cfg.IsProduction() {
			dbClient.Close()
			return nil, fmt.Errorf("bootstrap admin required in production: %w", err)
		}
		log.Warn("bootstrap admin failed in dev — dev company writes will fail on audit FK", "err", err)
	}
	return &Factory{
		cfg:              cfg,
		log:              log,
		db:               dbClient,
		cryptoMgr:        cm,
		bootstrapAdminID: bootstrapID,
	}, nil
}

func verifySchema(ctx context.Context, c *db.Client) error {
	requiredTables := []string{
		"companies", "company_settings", "company_roles", "company_role_permissions",
		"company_users", "company_employees", "company_locations", "company_status_history",
		"platform_admin_users", "platform_admin_roles", "platform_admin_role_permissions",
		"permissions", "company_devices", "device_sessions", "otp_requests", "mpin_attempts",
		"employee_location_access", "platform_admin_sessions",
		"idempotency_keys", "audit_log", "daily_consumption", "monthly_consumption", "reorder_rules",
		"notifications", "notification_deliveries", "approval_requests",
		"stock_take_sessions", "stock_take_lines", "output_entries",
		"bom_headers", "bom_inputs", "bom_co_outputs",
		"production_holds", "production_hold_allocations",
		"production_runs", "production_run_materials", "production_run_outputs",
		"sync_batches", "sync_batch_items",
		"bulk_setup_jobs", "ledger_export_jobs",
		"plans", "subscriptions", "subscription_events",
		"subscription_invoices", "subscription_invoice_items",
		"payments", "refunds", "coupons", "coupon_redemptions",
		"subscription_reminders", "webhook_events", "billing_contacts",
	}
	for _, t := range requiredTables {
		var exists bool
		err := c.DBTX().QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, t).Scan(&exists)
		if err != nil {
			return fmt.Errorf("boot: table check failed for %q: %w", t, err)
		}
		if !exists {
			return fmt.Errorf("boot: required table %q is missing — run `make migrate-up`", t)
		}
	}
	type reqConstraint struct{ table, name string }
	requiredConstraints := []reqConstraint{
		{"platform_admin_users", "uq_platform_admin_users_phone_hash"},
		{"platform_admin_users", "unique_super_admin_user"},
		{"platform_admin_users", "platform_admin_users_username_key"},
		{"platform_admin_users", "chk_pau_phone_hash_format"},
		{"company_users", "uq_company_users_phone_hash"},
		{"company_users", "unique_company_user_username"},
		{"company_users", "chk_cu_phone_hash_format"},
	}
	for _, rc := range requiredConstraints {
		var exists bool
		err := c.DBTX().QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_constraint
				WHERE conname = $1 AND conrelid = $2::regclass
			)`, rc.name, rc.table).Scan(&exists)
		if err != nil {
			return fmt.Errorf("boot: constraint check failed for %s.%s: %w", rc.table, rc.name, err)
		}
		if !exists {
			return fmt.Errorf(
				"boot: required constraint %q missing on %q — tracker says applied but DDL did not run; apply the migration file manually",
				rc.name, rc.table,
			)
		}
	}
	var (
		dbVersion int64
		dirty     bool
	)
	err := c.DBTX().QueryRow(ctx,
		`SELECT version, dirty FROM schema_migrations LIMIT 1`,
	).Scan(&dbVersion, &dirty)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return fmt.Errorf("boot: schema_migrations table missing — run `make migrate-up`")
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("boot: schema_migrations is empty — run `make migrate-up`")
		}
		return fmt.Errorf("boot: schema_migrations check failed: %w", err)
	}
	if dirty {
		return fmt.Errorf(
			"boot: schema_migrations is dirty at version %d — a migration failed partway; fix manually before restarting",
			dbVersion,
		)
	}
	files, err := os.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("boot: cannot read migrations dir: %w", err)
	}
	maxFileVersion := 0
	fileCount := 0
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		fileCount++
		parts := strings.SplitN(name, "_", 2)
		if len(parts) < 1 {
			continue
		}
		v, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		if v > maxFileVersion {
			maxFileVersion = v
		}
	}
	switch {
	case int(dbVersion) < maxFileVersion:
		return fmt.Errorf(
			"boot: DB is at migration %d but %d .up.sql files exist (highest is %d) — run `make migrate-up`",
			dbVersion, fileCount, maxFileVersion,
		)
	case int(dbVersion) > maxFileVersion:
		slog.Warn("schema_migrations is ahead of on-disk files",
			"db_version", dbVersion, "max_file_version", maxFileVersion)
	}
	slog.Info("schema guard passed",
		"tables", len(requiredTables),
		"constraints", len(requiredConstraints),
		"migration_version", dbVersion,
	)
	return nil
}

func bootstrapConfig() platform.BootstrapConfig {
	return platform.BootstrapConfig{
		Enabled:  getEnvBool("BOOTSTRAP_ADMIN_ENABLED", true),
		Username: getEnvOr("BOOTSTRAP_ADMIN_USERNAME", "superadmin"),
		FullName: getEnvOr("BOOTSTRAP_ADMIN_FULL_NAME", "Platform Administrator"),
		Phone:    getEnvOr("BOOTSTRAP_ADMIN_PHONE", "+917206583437"),
		Password: getEnvOr("BOOTSTRAP_ADMIN_PASSWORD", "Savi1001@@@"),
	}
}

func (f *Factory) Config() *config.Config      { return f.cfg }
func (f *Factory) Logger() *slog.Logger        { return f.log }
func (f *Factory) DB() *db.Client              { return f.db }
func (f *Factory) Crypto() *crypto.Manager     { return f.cryptoMgr }
func (f *Factory) BootstrapAdminID() uuid.UUID { return f.bootstrapAdminID }

func (f *Factory) Metrics() *obs.Metrics {
	if f.metrics == nil {
		f.metrics = obs.NewMetrics(f.db)
	}
	return f.metrics
}

func (f *Factory) Router() chi.Router {
	f.routerOnce.Do(func() { f.router = buildRouter(f) })
	return f.router
}

func (f *Factory) Health(ctx context.Context) error { return f.db.HealthCheck(ctx) }

func (f *Factory) StartExpiryWorker() {
	f.workerOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		f.workerCancel = cancel

		f.worker = billing.NewExpiryWorker(f.db, f.BillingSubRepo(), f.log)
		f.worker.Start(ctx)

		f.syncWorker = f.SyncWorkerPool()
		f.syncWorker.Start(ctx)

		f.pushWorker = notifications.NewPushWorker(f.db, f.log)
		f.pushWorker.Start(ctx)

		f.cleanupWorker = housekeeping.NewCleanupWorker(f.db, f.log)
		f.cleanupWorker.Start(ctx)

		f.bulkWorker = f.BulkSetupWorker()
		f.bulkWorker.Start(ctx)

		f.ledgerExportWorker = f.LedgerExportWorker()
		f.ledgerExportWorker.Start(ctx)
	})
}

func (f *Factory) Close() {
	f.closeOnce.Do(func() {
		if f.workerCancel != nil {
			f.workerCancel()
		}
		if f.worker != nil {
			f.worker.Stop()
		}
		if f.syncWorker != nil {
			f.syncWorker.Stop()
		}
		if f.pushWorker != nil {
			f.pushWorker.Stop()
		}
		if f.cleanupWorker != nil {
			f.cleanupWorker.Stop()
		}
		if f.bulkWorker != nil {
			f.bulkWorker.Stop()
		}
		if f.ledgerExportWorker != nil {
			f.ledgerExportWorker.Stop()
		}
		f.db.Close()
	})
}

func (f *Factory) AuditRepository() *audit.Repository {
	if f.auditRepo == nil {
		repo := audit.NewPostgresRepository()
		f.auditRepo = &repo
	}
	return f.auditRepo
}

func (f *Factory) AuditService() *audit.Service {
	if f.auditSvc == nil {
		f.auditSvc = audit.NewService(f.db, *f.AuditRepository())
		f.auditSvc.SetLogger(f.log)
		f.auditSvc.SetObserver(f.Metrics())
	}
	return f.auditSvc
}

func (f *Factory) AuditHandler() *audit.Handler {
	if f.auditHdlr == nil {
		f.auditHdlr = audit.NewHandler(f.AuditService())
	}
	return f.auditHdlr
}

func (f *Factory) IdempotencyStore() idempotency.Store {
	if f.idemStore == nil {
		f.idemStore = idempotency.NewPostgresStore(24 * time.Hour)
	}
	return f.idemStore
}

func (f *Factory) AdminRepository() *platform.AdminRepository {
	if f.adminRepo == nil {
		f.adminRepo = platform.NewAdminRepository(f.db, f.cryptoMgr)
	}
	return f.adminRepo
}

func (f *Factory) AdminService() *platform.AdminService {
	if f.adminSvc == nil {
		f.adminSvc = platform.NewAdminService(
			f.db, f.AdminRepository(), f.AuditService(),
			f.IdempotencyStore(), f.cryptoMgr, f.log,
		)
	}
	return f.adminSvc
}

func (f *Factory) AdminHandler() *platform.AdminHandler {
	if f.adminHdlr == nil {
		f.adminHdlr = platform.NewAdminHandler(f.AdminService())
	}
	return f.adminHdlr
}

func (f *Factory) BillingPlanRepo() *billing.PlanRepository {
	if f.billingPlanRepo == nil {
		f.billingPlanRepo = billing.NewPlanRepository(f.db)
	}
	return f.billingPlanRepo
}

func (f *Factory) BillingSubRepo() *billing.SubscriptionRepository {
	if f.billingSubRepo == nil {
		f.billingSubRepo = billing.NewSubscriptionRepository(f.db)
	}
	return f.billingSubRepo
}

func (f *Factory) BillingService() *billing.Service {
	if f.billingSvc == nil {
		f.billingSvc = billing.NewService(
			f.db,
			f.BillingPlanRepo(),
			f.BillingSubRepo(),
			f.AuditService(),
			f.IdempotencyStore(),
			f.log,
		)
	}
	return f.billingSvc
}

func (f *Factory) CompanyRepository() *companies.Repository {
	if f.companyRepo == nil {
		f.companyRepo = companies.NewRepository(f.db)
	}
	return f.companyRepo
}

func (f *Factory) CompanyService() *companies.Service {
	if f.companySvc == nil {
		f.companySvc = companies.NewService(
			f.db,
			f.CompanyRepository(),
			f.AuditService(),
			f.cryptoMgr,
			f.BillingService(),
			f.log,
		)
	}
	return f.companySvc
}

func (f *Factory) CompanyHandler() *companies.Handler {
	if f.companyHdlr == nil {
		f.companyHdlr = companies.NewHandler(f.CompanyService())
	}
	return f.companyHdlr
}

func getEnvOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getEnvBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func (f *Factory) BillingInvoiceRepo() *billing.InvoiceRepository {
	if f.billingInvRepo == nil {
		f.billingInvRepo = billing.NewInvoiceRepository(f.db)
	}
	return f.billingInvRepo
}

func (f *Factory) BillingPaymentRepo() *billing.PaymentRepository {
	if f.billingPayRepo == nil {
		f.billingPayRepo = billing.NewPaymentRepository(f.db)
	}
	return f.billingPayRepo
}

func (f *Factory) BillingCouponRepo() *billing.CouponRepository {
	if f.billingCouponRepo == nil {
		f.billingCouponRepo = billing.NewCouponRepository(f.db)
	}
	return f.billingCouponRepo
}

func (f *Factory) BillingCouponService() *billing.CouponService {
	if f.billingCouponSvc == nil {
		f.billingCouponSvc = billing.NewCouponService(
			f.db,
			f.BillingCouponRepo(),
			f.AuditService(),
			f.log,
		)
	}
	return f.billingCouponSvc
}

func (f *Factory) BillingPaymentService() *billing.PaymentService {
	if f.billingPaySvc == nil {
		f.billingPaySvc = billing.NewPaymentService(
			f.db,
			f.BillingInvoiceRepo(),
			f.BillingPaymentRepo(),
			f.BillingSubRepo(),
			f.BillingPlanRepo(),
			f.BillingCouponService(),
			f.AuditService(),
			f.log,
		)
		f.billingPaySvc.SetRazorpayKeys(f.cfg.Razorpay.KeyID, f.cfg.Razorpay.KeySecret)
	}
	return f.billingPaySvc
}

func (f *Factory) RazorpayWebhookService() *billing.RazorpayWebhookService {
	if f.razorpayWebhookSvc == nil {
		f.razorpayWebhookSvc = billing.NewRazorpayWebhookService(
			f.db,
			f.cfg.Razorpay.WebhookSecret,
			f.BillingInvoiceRepo(),
			f.BillingPaymentRepo(),
			f.BillingSubRepo(),
			f.BillingPaymentService(),
			f.log,
		)
	}
	return f.razorpayWebhookSvc
}

func (f *Factory) BillingHandler() *billing.Handler {
	if f.billingHdlr == nil {
		f.billingHdlr = billing.NewHandler(
			f.BillingService(),
			f.BillingPaymentService(),
			f.BillingCouponService(),
			f.RazorpayWebhookService(),
		)
	}
	return f.billingHdlr
}

func (f *Factory) JWTService() *auth.JWTService {
	if f.jwtSvc == nil {
		svc, err := auth.NewJWTService(f.cfg.JWT.Secret, f.cfg.JWT.AccessTTL, f.cfg.JWT.RefreshTTL)
		if err != nil {
			panic(fmt.Sprintf("jwt service init: %v", err))
		}
		f.jwtSvc = svc
	}
	return f.jwtSvc
}

func (f *Factory) DeviceRepository() *auth.DeviceRepository {
	if f.deviceRepo == nil {
		f.deviceRepo = auth.NewDeviceRepository()
	}
	return f.deviceRepo
}

func (f *Factory) SessionService() *auth.SessionService {
	if f.sessionSvc == nil {
		f.sessionSvc = auth.NewSessionService(f.db, f.DeviceRepository(), f.JWTService(), f.log)
	}
	return f.sessionSvc
}

func (f *Factory) PasswordService() *auth.PasswordService {
	if f.passSvc == nil {
		f.passSvc = auth.NewPasswordService(f.db, f.DeviceRepository(), f.SessionService(), f.cryptoMgr, f.log)
	}
	return f.passSvc
}

func (f *Factory) AuthHandler() *auth.Handler {
	if f.authHdlr == nil {
		f.authHdlr = auth.NewHandler(f.PasswordService(), f.SessionService())
	}
	return f.authHdlr
}

func (f *Factory) PlatformDeviceHandler() *platform.DeviceHandler {
	if f.platformDevHdlr == nil {
		f.platformDevHdlr = platform.NewDeviceHandler(f.db, f.SessionService(), f.AuditService())
	}
	return f.platformDevHdlr
}

func (f *Factory) StoreRepository() *store.Repository {
	if f.storeRepo == nil {
		f.storeRepo = store.NewRepository(f.cryptoMgr)
	}
	return f.storeRepo
}

func (f *Factory) StoreHandler() *store.Handler {
	if f.storeHdlr == nil {
		f.storeHdlr = store.NewHandler(f.StoreService())
	}
	return f.storeHdlr
}

func (f *Factory) BulkSetupWorker() *store.BulkSetupWorker {
	if f.bulkWorker == nil {
		f.bulkWorker = store.NewBulkSetupWorker(f.db, f.StoreService(), f.log)
	}
	return f.bulkWorker
}

func (f *Factory) CatalogRefRepo() *catalog.RefRepository {
	if f.catRefRepo == nil {
		f.catRefRepo = catalog.NewRefRepository()
	}
	return f.catRefRepo
}

func (f *Factory) CatalogRefService() *catalog.RefService {
	if f.catRefSvc == nil {
		f.catRefSvc = catalog.NewRefService(f.db, f.CatalogRefRepo(), f.AuditService())
	}
	return f.catRefSvc
}

func (f *Factory) CatalogRefHandler() *catalog.RefHandler {
	if f.catRefHdlr == nil {
		f.catRefHdlr = catalog.NewRefHandler(f.CatalogRefService())
	}
	return f.catRefHdlr
}

func (f *Factory) CatalogItemRepo() *catalog.ItemRepository {
	if f.catItemRepo == nil {
		f.catItemRepo = catalog.NewItemRepository()
	}
	return f.catItemRepo
}

func (f *Factory) CatalogItemService() *catalog.ItemService {
	if f.catItemSvc == nil {
		f.catItemSvc = catalog.NewItemService(f.db, f.CatalogItemRepo(), f.CatalogRefRepo(), f.AuditService())
	}
	return f.catItemSvc
}

func (f *Factory) CatalogItemHandler() *catalog.ItemHandler {
	if f.catItemHdlr == nil {
		f.catItemHdlr = catalog.NewItemHandler(f.CatalogItemService())
	}
	return f.catItemHdlr
}

func (f *Factory) NotificationsRepository() *notifications.Repository {
	if f.notifRepo == nil {
		f.notifRepo = notifications.NewRepository()
	}
	return f.notifRepo
}

func (f *Factory) NotificationsService() *notifications.Service {
	if f.notifSvc == nil {
		f.notifSvc = notifications.NewService(f.db, f.NotificationsRepository(), f.log)
	}
	return f.notifSvc
}

func (f *Factory) NotificationsHandler() *notifications.Handler {
	if f.notifHdlr == nil {
		f.notifHdlr = notifications.NewHandler(f.NotificationsService())
	}
	return f.notifHdlr
}

func (f *Factory) LedgerRepository() *ledger.Repository {
	if f.ledgerRepo == nil {
		f.ledgerRepo = ledger.NewRepository()
	}
	return f.ledgerRepo
}

func (f *Factory) LedgerService() *ledger.Service {
	if f.ledgerSvc == nil {
		f.ledgerSvc = ledger.NewService(f.db, f.LedgerRepository(), f.AuditService(), f.log)
		f.ledgerSvc.SetEventHook(f.NotificationsService())
		f.ledgerSvc.SetApprovalHook(f.ApprovalsService())
	}
	return f.ledgerSvc
}

func (f *Factory) LedgerHandler() *ledger.Handler {
	if f.ledgerHdlr == nil {
		f.ledgerHdlr = ledger.NewHandler(f.LedgerService())
	}
	return f.ledgerHdlr
}

func (f *Factory) LedgerExportWorker() *ledger.ExportWorker {
	if f.ledgerExportWorker == nil {
		f.ledgerExportWorker = ledger.NewExportWorker(f.db, f.LedgerService(), f.log)
	}
	return f.ledgerExportWorker
}

func (f *Factory) ApprovalsRepository() *approvals.Repository {
	if f.approvalsRepo == nil {
		f.approvalsRepo = approvals.NewRepository()
	}
	return f.approvalsRepo
}

func (f *Factory) ApprovalsService() *approvals.Service {
	if f.approvalsSvc == nil {
		f.approvalsSvc = approvals.NewService(
			f.db,
			f.ApprovalsRepository(),
			f.LedgerService(),
			f.NotificationsService(),
			f.AuditService(),
			f.log,
		)
		f.approvalsSvc.SetStockTakeApprover(f.StockTakeService())
	}
	return f.approvalsSvc
}

func (f *Factory) ApprovalsHandler() *approvals.Handler {
	if f.approvalsHdlr == nil {
		f.approvalsHdlr = approvals.NewHandler(f.ApprovalsService())
	}
	return f.approvalsHdlr
}

func (f *Factory) StockTakeRepository() *stocktake.Repository {
	if f.stockTakeRepo == nil {
		f.stockTakeRepo = stocktake.NewRepository()
	}
	return f.stockTakeRepo
}

func (f *Factory) StockTakeService() *stocktake.Service {
	if f.stockTakeSvc == nil {
		f.stockTakeSvc = stocktake.NewService(
			f.db,
			f.StockTakeRepository(),
			f.LedgerRepository(),
			f.LedgerService(),
			f.ApprovalsRepository(),
			f.NotificationsService(),
			f.AuditService(),
			f.log,
		)
	}
	return f.stockTakeSvc
}

func (f *Factory) StockTakeHandler() *stocktake.Handler {
	if f.stockTakeHdlr == nil {
		f.stockTakeHdlr = stocktake.NewHandler(f.StockTakeService())
	}
	return f.stockTakeHdlr
}

func (f *Factory) BOMRepository() *bom.Repository {
	if f.bomRepo == nil {
		f.bomRepo = bom.NewRepository()
	}
	return f.bomRepo
}

func (f *Factory) BOMService() *bom.Service {
	if f.bomSvc == nil {
		f.bomSvc = bom.NewService(
			f.db,
			f.BOMRepository(),
			f.LedgerService(),
			f.NotificationsService(),
			f.AuditService(),
			f.log,
		)
	}
	return f.bomSvc
}

func (f *Factory) BOMHandler() *bom.Handler {
	if f.bomHdlr == nil {
		f.bomHdlr = bom.NewHandler(f.BOMService())
	}
	return f.bomHdlr
}

func (f *Factory) ProductionRepository() *production.Repository {
	if f.productionRepo == nil {
		f.productionRepo = production.NewRepository()
	}
	return f.productionRepo
}

func (f *Factory) ProductionService() *production.Service {
	if f.productionSvc == nil {
		f.productionSvc = production.NewService(f.db, f.ProductionRepository(), f.AuditService(), f.log)
	}
	return f.productionSvc
}

func (f *Factory) ProductionHandler() *production.Handler {
	if f.productionHdlr == nil {
		f.productionHdlr = production.NewHandler(f.ProductionService())
	}
	return f.productionHdlr
}

func (f *Factory) ReportsRepository() *reports.Repository {
	if f.reportsRepo == nil {
		f.reportsRepo = reports.NewRepository()
	}
	return f.reportsRepo
}

func (f *Factory) ReportsService() *reports.Service {
	if f.reportsSvc == nil {
		f.reportsSvc = reports.NewService(f.db, f.ReportsRepository())
	}
	return f.reportsSvc
}

func (f *Factory) ReportsHandler() *reports.Handler {
	if f.reportsHdlr == nil {
		f.reportsHdlr = reports.NewHandler(f.ReportsService())
	}
	return f.reportsHdlr
}

func (f *Factory) SyncRepository() *storesync.Repository {
	if f.syncRepo == nil {
		f.syncRepo = storesync.NewRepository()
	}
	return f.syncRepo
}

func (f *Factory) SyncService() *storesync.Service {
	if f.syncSvc == nil {
		f.syncSvc = storesync.NewService(
			f.db,
			f.SyncRepository(),
			f.DeviceRepository(),
			f.LedgerService(),
			f.ProductionService(),
			f.StockTakeService(),
			f.NotificationsService(),
			f.log,
		)
	}
	return f.syncSvc
}

func (f *Factory) SyncWorkerPool() *storesync.WorkerPool {
	if f.syncWorker == nil {
		pool := storesync.NewWorkerPool(f.db, f.SyncRepository(), f.SyncService(), f.log, 12)
		f.SyncService().SetWakeup(pool.Wakeup)
		f.syncWorker = pool
	}
	return f.syncWorker
}

func (f *Factory) SyncHandler() *storesync.Handler {
	if f.syncHdlr == nil {
		f.syncHdlr = storesync.NewHandler(f.SyncService())
	}
	return f.syncHdlr
}

func (f *Factory) StoreService() *store.Service {
	if f.storeSvc == nil {
		f.storeSvc = store.NewService(f.db, f.StoreRepository(), f.AuditService(), f.cryptoMgr, f.log)
		f.storeSvc.SetNotifications(f.NotificationsService())
		f.storeSvc.SetLedger(f.LedgerService())
	}
	return f.storeSvc
}