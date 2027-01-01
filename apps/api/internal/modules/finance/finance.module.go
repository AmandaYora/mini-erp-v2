package finance

import (
	"database/sql"
	"net/http"

	auditcontracts "mini-erp/internal/modules/audit/contracts"
	authcontracts "mini-erp/internal/modules/auth/contracts"
	branchcontracts "mini-erp/internal/modules/branch/contracts"
	companycontracts "mini-erp/internal/modules/company/contracts"
	deliverycontracts "mini-erp/internal/modules/delivery/contracts"
	"mini-erp/internal/modules/finance/application"
	"mini-erp/internal/modules/finance/contracts"
	"mini-erp/internal/modules/finance/infrastructure"
	"mini-erp/internal/modules/finance/presentation"
	goodsreceiptcontracts "mini-erp/internal/modules/goodsreceipt/contracts"
	mediacontracts "mini-erp/internal/modules/media/contracts"
	partycontracts "mini-erp/internal/modules/party/contracts"
	paymentcontracts "mini-erp/internal/modules/payment/contracts"
	productcontracts "mini-erp/internal/modules/product/contracts"
	purchasereturncontracts "mini-erp/internal/modules/purchasereturn/contracts"
	purchasingcontracts "mini-erp/internal/modules/purchasing/contracts"
	salescontracts "mini-erp/internal/modules/sales/contracts"
	salesreturncontracts "mini-erp/internal/modules/salesreturn/contracts"
	stockcontracts "mini-erp/internal/modules/stock/contracts"
)

// Module wires the finance bounded context.
type Module struct {
	svc     *application.Service
	handler *presentation.Handler
}

// NewModule builds finance over its own tables plus provider contracts.
// Finance is the top consumer: it reads every transactional module through
// contracts and owns the only books.
func NewModule(
	db *sql.DB,
	branches branchcontracts.BranchClient,
	products productcontracts.ProductClient,
	parties partycontracts.PartyClient,
	purchasing purchasingcontracts.PurchaseOrderClient,
	sales salescontracts.SalesOrderClient,
	salesReturns salesreturncontracts.SalesReturnClient,
	purchaseReturns purchasereturncontracts.PurchaseReturnClient,
	goodsreceipt goodsreceiptcontracts.GoodsReceiptClient,
	delivery deliverycontracts.DeliveryClient,
	payment paymentcontracts.PaymentClient,
	stock stockcontracts.StockClient,
	audit auditcontracts.AuditClient,
	salesOps salescontracts.SalesOpsClient,
	purchOps purchasingcontracts.PurchasingOpsClient,
	branchAccess presentation.BranchAccessFunc,
	media mediacontracts.MediaClient,
	company companycontracts.CompanyClient,
) *Module {
	svc := application.NewService(infrastructure.NewRepository(db),
		branches, products, parties, purchasing, sales, salesReturns, purchaseReturns,
		goodsreceipt, delivery, payment, stock, audit)
	// The readiness gate needs the operational order surfaces; "all branches"
	// reports need the user's branch access. Both are plain inputs now.
	svc.SetOps(salesOps, purchOps)
	// Supporting scans of fiscal corrections (FN-07).
	svc.SetMedia(media)
	// The annual close workbook names the business it is about.
	svc.SetCompany(company)
	handler := presentation.NewHandler(svc)
	handler.SetBranchAccess(branchAccess)
	return &Module{svc: svc, handler: handler}
}

// Finance exposes the public contract to other modules.
func (m *Module) Finance() contracts.FinanceClient {
	return m.svc
}

// Health exposes the read-only data-health checks (ADR-0025).
func (m *Module) Health() contracts.HealthClient { return m.svc }

// Reverser exposes the cancelled-document reversal (payments/returns call it).
func (m *Module) Reverser() contracts.SourceReverser { return m.svc }

// PurchaseCorrectionGate exposes the period check and stock/HPP split the
// purchasing price correction reads (ADR-0023).
func (m *Module) PurchaseCorrectionGate() contracts.PurchaseCorrectionGate { return m.svc }

// Service exposes use cases to the dev seed (composition root privilege).
func (m *Module) Service() *application.Service {
	return m.svc
}

// RegisterRoutes mounts endpoints with the auth-built permission wrapper.
func (m *Module) RegisterRoutes(mux *http.ServeMux, perm authcontracts.Permission, branchGuard func(http.Handler) http.Handler, authn func(func(http.ResponseWriter, *http.Request)) http.Handler) {
	presentation.RegisterRoutes(mux, m.handler, perm, branchGuard, authn)
}

// BankAccounts exposes the rekening surface to sales and payment (ADR-0026).
func (m *Module) BankAccounts() contracts.BankAccountClient { return m.svc }

// Verify reports late-bound dependencies that bootstrap.Wire has not set, so a
// forgotten edge fails at startup instead of at the first request.
func (m *Module) Verify() error {
	if err := m.svc.Verify(); err != nil {
		return err
	}
	return m.handler.Verify()
}
