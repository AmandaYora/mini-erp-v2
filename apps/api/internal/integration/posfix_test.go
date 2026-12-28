package integration

import (
	"errors"
	"strings"
	"testing"

	"mini-erp/cmd/posfix/fix"
	deliverycontracts "mini-erp/internal/modules/delivery/contracts"
	paymentcontracts "mini-erp/internal/modules/payment/contracts"
	salescontracts "mini-erp/internal/modules/sales/contracts"
)

// 2026-12-28: POS orders stranded without a shipment are finished by cmd/posfix
// through the application services: shipped when the goods left, cancelled with
// their payment when the sale was entered twice.

func newPosfixDeps(t *testing.T) (shopFixture, fix.Deps) {
	t.Helper()
	freshDB(t)
	fx := newShop(t, ctx())
	users := testMods.user.Service()
	for _, c := range [][]string{{"OPS", "opspos", "delivery.create,payment.archive,sales.archive"}, {"KSR", "kasirpos", "delivery.create"}} {
		for _, cat := range []func() error{
			func() error { return users.EnsurePermissions(ctx(), deliverycontracts.PermissionCatalog()) },
			func() error { return users.EnsurePermissions(ctx(), paymentcontracts.PermissionCatalog()) },
			func() error { return users.EnsurePermissions(ctx(), salescontracts.PermissionCatalog()) },
		} {
			if err := cat(); err != nil {
				t.Fatal(err)
			}
		}
		role := makeRole(t, c[0], c[0])
		if err := users.SetRolePermissions(ctx(), 0, role, strings.Split(c[2], ",")); err != nil {
			t.Fatal(err)
		}
		makeUserWithRole(t, fx.branchID, c[1], role)
	}
	return fx, fix.Deps{DB: testMods.db, Sales: testMods.sales.Service(), Deliveries: testMods.delivery.Service(),
		Payments: testMods.payment.Service(), Stock: testMods.stock.Service(), Users: testMods.user.Users(), Roles: testMods.user.Roles()}
}

// strandedOrder is a confirmed POS order without a shipment, paid or not.
func strandedOrder(t *testing.T, fx shopFixture, ref string, qty float64, paid bool) *salescontracts.SalesOrder {
	t.Helper()
	o, _, err := testMods.sales.Service().CreateOrderIdempotent(ctx(), 0, fx.branchID, posOrderInput(fx, ref, qty))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testMods.sales.Service().ConfirmOrder(ctx(), 0, fx.branchID, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := testMods.db.Exec(`UPDATE sales_orders SET order_date = '2026-01-05' WHERE id = ?`, o.ID); err != nil {
		t.Fatal(err)
	}
	if paid {
		if _, err := testMods.payment.Service().Create(ctx(), 0, fx.branchID, 0, "cash", "", "", o.GrandTotal, payAll(o.ID, o.GrandTotal)); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

func TestPosfixShipsAndCancels(t *testing.T) {
	fx, deps := newPosfixDeps(t)
	sold := strandedOrder(t, fx, "sold", 30, true)
	dup := strandedOrder(t, fx, "dup", 30, true)
	unpaid := strandedOrder(t, fx, "unpaid", 5, false)
	lines := []fix.Line{
		{OrderNumber: sold.Number, Action: fix.ActionShip, Reason: "barang keluar"},
		{OrderNumber: dup.Number, Action: fix.ActionCancel, Reason: "input ganda"},
		{OrderNumber: unpaid.Number, Action: fix.ActionCancel, Reason: "diinput ulang"},
	}
	opt := fix.Options{BranchID: fx.branchID, Actor: "opspos"}
	res, err := fix.Run(ctx(), deps, opt, lines)
	if err != nil {
		t.Fatalf("dry run: %v %+v", err, res)
	}
	for _, r := range res {
		if r.Status != fix.StatusPlanned {
			t.Fatalf("dry run line = %+v", r)
		}
	}
	if onHand, _ := balanceAt(t, fx, fx.locationID); onHand != 50 {
		t.Fatalf("dry run moved stock: %v", onHand)
	}
	opt.Commit = true
	for run, want := range []string{fix.StatusApplied, fix.StatusDone} { // the second run writes nothing
		res, err = fix.Run(ctx(), deps, opt, lines)
		if err != nil {
			t.Fatalf("run %d: %v %+v", run, err, res)
		}
		for _, r := range res {
			if r.Status != want {
				t.Fatalf("run %d line = %+v, want %s", run, r, want)
			}
		}
		if onHand, reserved := balanceAt(t, fx, fx.locationID); onHand != 20 || reserved != 0 {
			t.Fatalf("run %d: on_hand=%v reserved=%v; want 20 and 0", run, onHand, reserved)
		}
	}
	for id, want := range map[int64]struct {
		status string
		paid   int64
	}{sold.ID: {"completed", sold.GrandTotal}, dup.ID: {"cancelled", 0}, unpaid.ID: {"cancelled", 0}} {
		o, err := testMods.sales.Service().GetByID(ctx(), id)
		paid, perr := testMods.payment.Service().PaidForOrders(ctx(), paymentcontracts.OrderSales, []int64{id})
		if err != nil || perr != nil || o.Status != want.status || paid[id] != want.paid {
			t.Fatalf("order %d = %s paid %d (%v %v), want %+v", id, o.Status, paid[id], err, perr, want)
		}
	}
	notes, err := testMods.delivery.Service().ListBySO(ctx(), fx.branchID, sold.ID)
	if err != nil || len(notes) != 1 || !strings.HasPrefix(notes[0].DeliveryDate, "2026-01-05") {
		t.Fatalf("shipments = %+v, %v; want one dated like the order", notes, err)
	}
}

func TestPosfixRejectsUnsafeLines(t *testing.T) {
	fx, deps := newPosfixDeps(t)
	ok := strandedOrder(t, fx, "ok", 5, true)
	unpaid := strandedOrder(t, fx, "unpaid", 5, false)
	big1, big2 := strandedOrder(t, fx, "big1", 30, true), strandedOrder(t, fx, "big2", 30, true)
	regular, err := testMods.sales.Service().GetByID(ctx(), sellFixture(t, ctx(), fx, 1))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		actor, want string
		lines       []fix.Line
	}{
		"unpaid":                        {"opspos", "hanya order lunas", []fix.Line{{OrderNumber: unpaid.Number, Action: "ship", Reason: "x"}}},
		"stock is shared between lines": {"opspos", "kurang 10", []fix.Line{{OrderNumber: big1.Number, Action: "ship", Reason: "x"}, {OrderNumber: big2.Number, Action: "ship", Reason: "x"}}},
		"not a POS":                     {"opspos", "bukan order POS", []fix.Line{{OrderNumber: regular.Number, Action: "cancel", Reason: "x"}}},
		"no reason":                     {"opspos", "reason wajib", []fix.Line{{OrderNumber: ok.Number, Action: "ship"}}},
		"action":                        {"opspos", "ship atau cancel", []fix.Line{{OrderNumber: ok.Number, Action: "hapus", Reason: "x"}}},
		"twice":                         {"opspos", "dua kali", []fix.Line{{OrderNumber: ok.Number, Action: "ship", Reason: "x"}, {OrderNumber: ok.Number, Action: "cancel", Reason: "x"}}},
		"permission":                    {"kasirpos", "izin payment.archive", []fix.Line{{OrderNumber: ok.Number, Action: "cancel", Reason: "x"}}},
		"good and bad":                  {"opspos", "tidak ditemukan", []fix.Line{{OrderNumber: ok.Number, Action: "ship", Reason: "x"}, {OrderNumber: "ORD-TIDAK-ADA", Action: "ship", Reason: "x"}}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := fix.Run(ctx(), deps, fix.Options{BranchID: fx.branchID, Actor: tc.actor, Commit: true}, tc.lines)
			if !errors.Is(err, fix.ErrRejected) {
				t.Fatalf("err = %v, want ErrRejected (%+v)", err, res)
			}
			if last := res[len(res)-1]; last.Status != fix.StatusRejected || !strings.Contains(last.Detail, tc.want) {
				t.Fatalf("last line = %+v, want %q", last, tc.want)
			}
		})
	}
	if _, err := fix.Run(ctx(), deps, fix.Options{BranchID: fx.branchID, Actor: "tidakada"}, nil); err == nil {
		t.Fatal("an unknown actor was accepted")
	}
	if onHand, _ := balanceAt(t, fx, fx.locationID); onHand != 50 {
		t.Fatalf("a refused run moved stock: %v", onHand)
	}
}
