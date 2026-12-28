// Command posfix finishes POS orders stranded without a shipment, one human
// decision per order (ship or cancel). See package fix and RUNBOOK §6g.
//
//	posfix --file lines.json --branch-id N --actor USER [--commit]
//
// Without --commit it is a DRY RUN: every line is checked and nothing is
// written. --commit applies the lines only when none is rejected.
//
// Exit codes: 0 ok (dry run clean, or committed), 1 rejected / failed, 2 usage.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"mini-erp/cmd/posfix/fix"
	"mini-erp/internal/bootstrap"
	"mini-erp/internal/config"
	"mini-erp/internal/database"
	"mini-erp/internal/shared/logger"
	"mini-erp/internal/shared/signedurl"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("posfix", flag.ContinueOnError)
	fs.SetOutput(errOut)
	file := fs.String("file", "", "berkas JSON [{orderNumber, action: ship|cancel, reason}] (wajib)")
	branchID := fs.Int64("branch-id", 0, "cabang (wajib)")
	actor := fs.String("actor", "", "username pengguna yang tercatat (wajib; aktif dan berizin)")
	commit := fs.Bool("commit", false, "terapkan (bawaan: dry run)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *file == "" || *branchID <= 0 || strings.TrimSpace(*actor) == "" {
		fmt.Fprintln(errOut, "usage: posfix --file F --branch-id N --actor USER [--commit]")
		return 2
	}
	raw, err := os.ReadFile(*file)
	var lines []fix.Line
	if err == nil {
		err = json.Unmarshal(raw, &lines)
	}
	if err == nil && len(lines) == 0 {
		err = fmt.Errorf("%s: tidak ada baris", *file)
	}
	if err != nil {
		fmt.Fprintln(errOut, "posfix:", err)
		return 2
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(errOut, "posfix: config:", err)
		return 1
	}
	db, err := database.Open(cfg.DBDSN)
	if err != nil {
		fmt.Fprintln(errOut, "posfix: connect database:", err)
		return 1
	}
	defer func() { _ = db.Close() }()
	mods, err := bootstrap.Wire(db, bootstrap.Options{
		Log: logger.New(), JWTSecret: cfg.JWTSecret, AccessTTL: cfg.AccessTTL, RefreshTTL: cfg.RefreshTTL,
		Storage: cfg.Storage, MediaDir: cfg.MediaDir, Signer: signedurl.New(cfg.MediaSigningKey), SessionDir: cfg.SessionDir,
	})
	if err != nil {
		fmt.Fprintln(errOut, "posfix: wire modules:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results, err := fix.Run(ctx, fix.Deps{DB: db, Sales: mods.Sales.Service(), Deliveries: mods.Delivery.Service(),
		Payments: mods.Payment.Service(), Stock: mods.Stock.Service(), Users: mods.User.Users(), Roles: mods.User.Roles()},
		fix.Options{BranchID: *branchID, Actor: *actor, Commit: *commit}, lines)
	for _, r := range results {
		fmt.Fprintf(out, "%-11s %-6s %s  %s\n", r.Status, r.Action, r.OrderNumber, r.Detail)
	}
	if err != nil {
		fmt.Fprintln(errOut, "posfix:", err)
		return 1
	}
	return 0
}
