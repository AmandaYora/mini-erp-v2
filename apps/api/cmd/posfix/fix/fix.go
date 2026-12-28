// Package fix finishes POS orders left "confirmed" without a shipment by the
// cart-hold bug of 2026-12 (POST /deliveries refused the cart's own hold), via
// the same services the web app uses: nothing is written to a table directly.
//
//   - ship:   the goods left the store and the order is paid; its surat jalan is
//     created on the order date and confirmed, which completes the order.
//   - cancel: the sale was entered again; its payments are cancelled (journals
//     reversed), then the order.
//
// Which order gets which action is a human decision, given line by line. Runs
// are idempotent: an order already completed/cancelled as asked is "sudah".
//
// It lives under cmd/ (a composition root) because it drives several modules;
// the command in ../main.go is a thin wrapper.
package fix

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	deliveryapp "mini-erp/internal/modules/delivery/application"
	paymentapp "mini-erp/internal/modules/payment/application"
	salesapp "mini-erp/internal/modules/sales/application"
	salescontracts "mini-erp/internal/modules/sales/contracts"
	stockapp "mini-erp/internal/modules/stock/application"
	usercontracts "mini-erp/internal/modules/user/contracts"
)

// Actions.
const (
	ActionShip   = "ship"
	ActionCancel = "cancel"
)

// Line is the decision for one order.
type Line struct {
	OrderNumber string `json:"orderNumber"`
	Action      string `json:"action"`
	Reason      string `json:"reason"`
}

// Options select the branch and the user recorded on every document.
type Options struct {
	BranchID int64
	Actor    string
	Commit   bool
}

// Deps are the services the tool drives (production wiring via bootstrap).
type Deps struct {
	DB         *sql.DB
	Sales      *salesapp.Service
	Deliveries *deliveryapp.Service
	Payments   *paymentapp.Service
	Stock      *stockapp.Service
	Users      usercontracts.UserClient
	Roles      usercontracts.RoleClient
}

// Status of one line in the report.
const (
	StatusPlanned  = "rencana"
	StatusApplied  = "diterapkan"
	StatusDone     = "sudah"
	StatusRejected = "ditolak"
)

// Result reports one line.
type Result struct {
	OrderNumber string `json:"orderNumber"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	Detail      string `json:"detail"`
}

// ErrRejected is returned when validation refused at least one line; nothing
// is written then, even with Commit.
var ErrRejected = errors.New("ada baris yang ditolak; tidak ada yang ditulis")

var permissions = map[string][]string{
	ActionShip:   {"delivery.create"},
	ActionCancel: {"payment.archive", "sales.archive"},
}

type posKey struct{ product, variant int64 }

type plan struct {
	order    *salescontracts.SalesOrder
	payments []payment
	reason   string
}

type payment struct {
	id     int64
	number string
	amount int64
}

// Run validates every line (a dry run writes nothing) and, with Commit and no
// rejected line, applies them one by one.
func Run(ctx context.Context, d Deps, o Options, lines []Line) ([]Result, error) {
	actorID, codes, err := loadActor(ctx, d, o)
	if err != nil {
		return nil, err
	}
	results := make([]Result, len(lines))
	plans := make([]plan, len(lines))
	seen := map[string]bool{}
	taken := map[posKey]float64{}
	rejected := false
	for i, ln := range lines {
		r := &results[i]
		r.OrderNumber, r.Action = strings.TrimSpace(ln.OrderNumber), strings.TrimSpace(ln.Action)
		plans[i].reason = strings.TrimSpace(ln.Reason)
		var problem string
		if seen[r.OrderNumber] {
			problem = "order muncul dua kali"
		}
		seen[r.OrderNumber] = true
		for _, c := range permissions[r.Action] {
			if problem == "" && !codes[c] {
				problem = "actor tidak memegang izin " + c
			}
		}
		if problem == "" {
			if problem, err = check(ctx, d, o, r, &plans[i], taken); err != nil {
				return results, err
			}
		}
		if problem != "" {
			r.Status, r.Detail, rejected = StatusRejected, problem, true
		}
	}
	if rejected {
		return results, ErrRejected
	}
	if !o.Commit {
		return results, nil
	}
	for i := range results {
		r := &results[i]
		if r.Status != StatusPlanned {
			continue
		}
		var detail string
		if r.Action == ActionShip {
			detail, err = ship(ctx, d, o.BranchID, actorID, plans[i])
		} else {
			detail, err = cancel(ctx, d, o.BranchID, actorID, plans[i])
		}
		if err != nil {
			r.Status, r.Detail = StatusRejected, err.Error()
			return results, fmt.Errorf("%s: %w (baris sebelumnya sudah diterapkan; jalankan ulang setelah diperbaiki)", r.OrderNumber, err)
		}
		r.Status, r.Detail = StatusApplied, detail
	}
	return results, nil
}

// check fills the plan of one line and returns why it must be refused ("" = ok).
func check(ctx context.Context, d Deps, o Options, r *Result, p *plan, taken map[posKey]float64) (string, error) {
	if r.Action != ActionShip && r.Action != ActionCancel {
		return "action harus ship atau cancel", nil
	}
	if p.reason == "" {
		return "reason wajib diisi", nil
	}
	so, err := d.Sales.GetByNumber(ctx, o.BranchID, r.OrderNumber)
	if err != nil {
		return "", err
	}
	if so == nil {
		return "order tidak ditemukan di cabang ini", nil
	}
	p.order = so
	if so.Channel != salescontracts.ChannelPOS {
		return "bukan order POS", nil
	}
	want := map[string]string{ActionShip: salescontracts.StatusCompleted, ActionCancel: salescontracts.StatusCancelled}[r.Action]
	if so.Status == want {
		r.Status, r.Detail = StatusDone, "order sudah "+want
		return "", nil
	}
	if so.Status != salescontracts.StatusConfirmed {
		return "status order " + so.Status + ", bukan confirmed", nil
	}
	if p.payments, err = activePayments(ctx, d.DB, so.ID); err != nil {
		return "", err
	}
	var paid int64
	names := make([]string, 0, len(p.payments))
	for _, pay := range p.payments {
		paid += pay.amount
		names = append(names, fmt.Sprintf("%s Rp%d", pay.number, pay.amount))
	}
	notes, err := d.Deliveries.ListBySO(ctx, o.BranchID, so.ID)
	if err != nil {
		return "", err
	}
	for _, n := range notes {
		// A draft left by an interrupted run of this tool is picked up again.
		if n.Status != "cancelled" && (r.Action != ActionShip || n.Status != "draft" || n.ClientRef != clientRef(so.ID)) {
			return "sudah punya surat jalan " + n.Number + " (" + n.Status + ")", nil
		}
	}
	r.Status = StatusPlanned
	if r.Action == ActionCancel {
		for _, pay := range p.payments {
			shared, err := paysOthers(ctx, d.DB, pay.id, so.ID)
			if err != nil {
				return "", err
			}
			if shared {
				return "pembayaran " + pay.number + " juga melunasi dokumen lain", nil
			}
		}
		r.Detail = "batalkan pembayaran [" + strings.Join(names, ", ") + "] lalu order"
		return "", nil
	}
	if paid != so.GrandTotal {
		return fmt.Sprintf("dibayar Rp%d dari Rp%d; hanya order lunas yang dikirim", paid, so.GrandTotal), nil
	}
	items := make([]string, 0, len(so.Items))
	for _, it := range so.Items {
		items = append(items, fmt.Sprintf("%s x%g", it.ProductName, it.Qty))
		if !it.StockTracked {
			continue
		}
		k := posKey{it.ProductID, it.VariantID}
		taken[k] += it.QtyBase
		_, short, err := d.Stock.Allocate(ctx, o.BranchID, it.ProductID, it.VariantID, taken[k])
		if err != nil {
			return "", err
		}
		if short > 1e-9 {
			return fmt.Sprintf("stok %s kurang %g", it.ProductName, short), nil
		}
	}
	r.Detail = "surat jalan " + dateOnly(so.OrderDate) + ": " + strings.Join(items, "; ")
	return "", nil
}

func ship(ctx context.Context, d Deps, branchID, actorID int64, p plan) (string, error) {
	lines := make([]deliveryapp.LineInput, 0, len(p.order.Items))
	for _, it := range p.order.Items {
		lines = append(lines, deliveryapp.LineInput{ProductID: it.ProductID, VariantID: it.VariantID, UOM: it.UOM, Qty: it.Qty})
	}
	n, _, err := d.Deliveries.CreateIdempotent(ctx, actorID, branchID, p.order.ID, dateOnly(p.order.OrderDate), p.reason,
		deliveryapp.DocInput{ClientRef: clientRef(p.order.ID)}, lines)
	if err != nil {
		return "", err
	}
	if _, err := d.Deliveries.Confirm(ctx, actorID, branchID, n.ID, deliveryapp.ConfirmInput{}); err != nil {
		return "", err
	}
	so, err := d.Sales.GetByID(ctx, p.order.ID)
	if err != nil {
		return "", err
	}
	if so == nil || so.Status != salescontracts.StatusCompleted {
		return "", errors.New("surat jalan " + n.Number + " terkonfirmasi tetapi order belum selesai")
	}
	return n.Number + ", order selesai", nil
}

func cancel(ctx context.Context, d Deps, branchID, actorID int64, p plan) (string, error) {
	for _, pay := range p.payments {
		if _, err := d.Payments.CancelWithReason(ctx, actorID, branchID, pay.id, p.reason); err != nil {
			return "", err
		}
	}
	if _, err := d.Sales.CancelOrderWithReason(ctx, actorID, branchID, p.order.ID, p.reason); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d pembayaran dan order dibatalkan", len(p.payments)), nil
}

func clientRef(orderID int64) string { return fmt.Sprintf("posfix:%d", orderID) }

func dateOnly(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

func activePayments(ctx context.Context, db *sql.DB, orderID int64) ([]payment, error) {
	rows, err := db.QueryContext(ctx, `SELECT p.id, p.number, a.amount FROM payment_allocations a
		JOIN payments p ON p.id = a.payment_id
		WHERE a.order_type = 'sales' AND a.order_id = ? AND p.status = 'active' ORDER BY p.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []payment
	for rows.Next() {
		var p payment
		if err := rows.Scan(&p.id, &p.number, &p.amount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// paysOthers reports whether the payment also settles another document or is
// half of an offset pair: cancelling it would reach beyond this order.
func paysOthers(ctx context.Context, db *sql.DB, paymentID, orderID int64) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM payment_allocations WHERE payment_id = ? AND NOT (order_type = 'sales' AND order_id = ?)) +
		(SELECT COUNT(*) FROM payments WHERE id = ? AND pair_id IS NOT NULL)`, paymentID, orderID, paymentID).Scan(&n)
	return n > 0, err
}

func loadActor(ctx context.Context, d Deps, o Options) (int64, map[string]bool, error) {
	name := strings.TrimSpace(o.Actor)
	u, err := d.Users.GetByUsername(ctx, name)
	if err != nil {
		return 0, nil, err
	}
	if u == nil || u.Status != "active" {
		return 0, nil, fmt.Errorf("actor %q tidak ditemukan atau tidak aktif", name)
	}
	roleIDs, err := d.Users.GetRoleIDs(ctx, u.ID)
	if err != nil {
		return 0, nil, err
	}
	list, err := d.Roles.GetPermissionCodes(ctx, roleIDs)
	if err != nil {
		return 0, nil, err
	}
	codes := map[string]bool{}
	for _, c := range list {
		codes[c] = true
	}
	access, err := d.Users.GetBranchAccess(ctx, u.ID)
	if err != nil {
		return 0, nil, err
	}
	for _, a := range access {
		if a.BranchID == o.BranchID {
			return u.ID, codes, nil
		}
	}
	return 0, nil, fmt.Errorf("actor %q tidak punya akses ke cabang %d", name, o.BranchID)
}
