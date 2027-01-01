package infrastructure

import (
	"context"
	"database/sql"

	"mini-erp/internal/shared/dbutil"
)

// Reads behind the annual close workbook (analysis/006). Every one of them
// honours the branch set of the ctx, like the other report readers.

const branchColumn = "branch_id"

// MonthFootings holds one account's debit/credit per month (index 0 = January).
type MonthFootings [12][2]int64

// MonthlyFootings sums the commercial books per account and month inside
// [from, to] (YYYY-MM-DD, one calendar year) with ONE grouped read of the
// daily rollup.
func (r *Repository) MonthlyFootings(ctx context.Context, branchID int64, from, to string) (map[int64]*MonthFootings, error) {
	cond, args := BranchCond(ctx, branchID, branchColumn)
	args = append(args, from, to)
	rows, err := r.db.QueryContext(ctx,
		`SELECT account_id, MONTH(entry_date), COALESCE(SUM(debit), 0), COALESCE(SUM(credit), 0)
		 FROM finance_account_daily
		 WHERE `+cond+` AND scope = 0 AND entry_date >= ? AND entry_date <= ?
		 GROUP BY account_id, MONTH(entry_date)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]*MonthFootings{}
	for rows.Next() {
		var account, debit, credit int64
		var month int
		if err := rows.Scan(&account, &month, &debit, &credit); err != nil {
			return nil, err
		}
		if out[account] == nil {
			out[account] = &MonthFootings{}
		}
		out[account][month-1] = [2]int64{debit, credit}
	}
	return out, rows.Err()
}

// BooksStart returns the first day the commercial books carry (YYYY-MM-DD),
// or "" when nothing was ever posted.
func (r *Repository) BooksStart(ctx context.Context, branchID int64) (string, error) {
	cond, args := BranchCond(ctx, branchID, branchColumn)
	var day sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT DATE_FORMAT(MIN(entry_date), '%Y-%m-%d') FROM finance_account_daily
		 WHERE `+cond+` AND scope = 0`, args...).Scan(&day)
	return day.String, err
}

// CostPositionsAsOf values the cost ledger from the movements that happened
// strictly before the UTC instant `before`. transferNet is the part moved by
// cross-branch transfers, which carry no journal by design.
func (r *Repository) CostPositionsAsOf(ctx context.Context, branchID int64, before string) (positions []CostPosition, transferNet float64, err error) {
	cond, args := BranchCond(ctx, branchID, branchColumn)
	args = append(args, before)
	rows, err := r.db.QueryContext(ctx,
		`SELECT product_id, variant_id,
			COALESCE(SUM(CASE WHEN direction = 'in' THEN qty_base ELSE -qty_base END), 0),
			COALESCE(SUM(total_cost), 0),
			COALESCE(SUM(CASE WHEN ref_type LIKE 'transfer%' THEN total_cost ELSE 0 END), 0)
		 FROM finance_inventory_cost_movements
		 WHERE `+cond+` AND COALESCE(moved_at, created_at) < ?
		 GROUP BY branch_id, product_id, variant_id`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p CostPosition
		var qty, total, transfer string
		if err := rows.Scan(&p.ProductID, &p.VariantID, &qty, &total, &transfer); err != nil {
			return nil, 0, err
		}
		p.Qty, p.Total = dbutil.ParseDecimal(qty), dbutil.ParseDecimal(total)
		transferNet += dbutil.ParseDecimal(transfer)
		positions = append(positions, p)
	}
	return positions, transferNet, rows.Err()
}

// TopExpenseLegs lists the largest debit legs on expense accounts other than
// `exclude` in the window. Reversed entries and their mirrors are left
// out: together they are zero, so neither is an expense of the year.
func (r *Repository) TopExpenseLegs(ctx context.Context, branchID int64, from, to string, exclude []int64, limit int) ([]LedgerAllRow, error) {
	cond, args := BranchCond(ctx, branchID, "e.branch_id")
	args = append(args, from, to)
	skip := ""
	for _, id := range exclude {
		skip += " AND a.id <> ?"
		args = append(args, id)
	}
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx,
		ledgerLineSelect+`
		 WHERE `+cond+commercialOnly+` AND e.entry_date >= ? AND e.entry_date <= ?
		   AND a.type = 'beban'`+skip+` AND l.debit > 0
		   AND e.status = 'posted' AND COALESCE(e.source_doc_type, '') <> 'reversal'
		 ORDER BY l.debit DESC, e.entry_date, l.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	var out []LedgerAllRow
	err = scanLedgerLines(rows, func(l LedgerAllRow) error {
		out = append(out, l)
		return nil
	})
	return out, err
}

// ledgerLineSelect is the column list scanLedgerLines reads.
const ledgerLineSelect = `SELECT e.branch_id, l.account_id, e.id, e.number, DATE_FORMAT(e.entry_date, '%Y-%m-%d'), e.memo, l.debit, l.credit,
			COALESCE(l.party_id, 0), COALESCE(l.product_id, 0), COALESCE(l.variant_id, 0), COALESCE(l.description, '')
		 FROM finance_journal_lines l
		 JOIN finance_journal_entries e ON e.id = l.entry_id
		 JOIN finance_accounts a ON a.id = l.account_id`

// scanLedgerLines hands every row to fn and closes the cursor.
func scanLedgerLines(rows *sql.Rows, fn func(LedgerAllRow) error) error {
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l LedgerAllRow
		if err := rows.Scan(&l.BranchID, &l.AccountID, &l.EntryID, &l.Number, &l.Date, &l.Memo, &l.Debit, &l.Credit,
			&l.PartyID, &l.ProductID, &l.VariantID, &l.Description); err != nil {
			return err
		}
		if err := fn(l); err != nil {
			return err
		}
	}
	return rows.Err()
}

// EachLedgerLine walks every commercial leg in the window ordered by account
// code, date, entry, line WITHOUT loading the range into memory. More than max
// legs is ErrLedgerTooLarge, never a silent truncation.
func (r *Repository) EachLedgerLine(ctx context.Context, branchID int64, from, to string, max int, fn func(LedgerAllRow) error) error {
	cond, args := BranchCond(ctx, branchID, "e.branch_id")
	conds := cond + commercialOnly
	if from != "" {
		conds += " AND e.entry_date >= ?"
		args = append(args, from)
	}
	if to != "" {
		conds += " AND e.entry_date <= ?"
		args = append(args, to)
	}
	args = append(args, max+1)
	rows, err := r.db.QueryContext(ctx,
		ledgerLineSelect+` WHERE `+conds+` ORDER BY a.code, e.entry_date, e.id, l.id LIMIT ?`, args...)
	if err != nil {
		return err
	}
	n := 0
	return scanLedgerLines(rows, func(l LedgerAllRow) error {
		if n++; n > max {
			return ErrLedgerTooLarge
		}
		return fn(l)
	})
}
