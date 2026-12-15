package ledger

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
)

type ledgerPDFMeta struct {
	CompanyName   string
	GodownLabel   string
	RangeLabel    string
	FilterSummary string
	GeneratedAt   time.Time
	Timezone      *time.Location
	IncludePrices bool
	Truncated     bool
}

func renderLedgerPDF(outPath string, rows []*StockTransaction, meta ledgerPDFMeta) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		return fmt.Errorf("create export dir: %w", err)
	}

	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetMargins(10, 12, 10)
	pdf.SetAutoPageBreak(true, 14)
	pdf.AliasNbPages("")

	drawTableHeader := func() {
		pdf.SetFillColor(241, 245, 249)
		pdf.SetTextColor(30, 41, 59)
		pdf.SetDrawColor(203, 213, 225)
		pdf.SetFont("Helvetica", "B", 8)

		if meta.IncludePrices {
			headers := []struct {
				w float64
				t string
				a string
			}{
				{30, "Date & Time", "L"},
				{26, "Godown", "L"},
				{18, "Type", "L"},
				{48, "Item", "L"},
				{22, "Qty", "R"},
				{28, "Rate / Value", "R"},
				{34, "Done By", "L"},
				{43, "To / Vendor / Line", "L"},
				{28, "Batch / Ref", "L"},
			}
			for _, h := range headers {
				pdf.CellFormat(h.w, 6.5, h.t, "1", 0, h.a, true, 0, "")
			}
		} else {
			headers := []struct {
				w float64
				t string
				a string
			}{
				{32, "Date & Time", "L"},
				{28, "Godown", "L"},
				{20, "Type", "L"},
				{56, "Item", "L"},
				{25, "Qty", "R"},
				{38, "Done By", "L"},
				{48, "To / Vendor / Line", "L"},
				{30, "Batch / Ref", "L"},
			}
			for _, h := range headers {
				pdf.CellFormat(h.w, 6.5, h.t, "1", 0, h.a, true, 0, "")
			}
		}
		pdf.Ln(-1)
	}

	pdf.SetHeaderFunc(func() {
		pdf.SetFont("Helvetica", "B", 13)
		pdf.SetTextColor(15, 23, 42)
		title := "Stock Ledger Report"
		if meta.CompanyName != "" {
			title = pdfClean(meta.CompanyName) + " - Stock Ledger"
		}
		pdf.CellFormat(185, 6.5, title, "", 0, "L", false, 0, "")

		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(71, 85, 105)
		pdf.CellFormat(92, 6.5, "Generated: "+meta.GeneratedAt.In(meta.Timezone).Format("02 Jan 2006 15:04"), "", 1, "R", false, 0, "")

		pdf.SetFont("Helvetica", "", 8.5)
		pdf.CellFormat(135, 5, "Godown: "+pdfClean(meta.GodownLabel)+"  |  Period: "+pdfClean(meta.RangeLabel), "", 0, "L", false, 0, "")
		pdf.CellFormat(142, 5, "Filters: "+pdfClean(meta.FilterSummary), "", 1, "R", false, 0, "")
		pdf.Ln(2)
		drawTableHeader()
	})

	pdf.SetFooterFunc(func() {
		pdf.SetY(-11)
		pdf.SetFont("Helvetica", "I", 8)
		pdf.SetTextColor(100, 116, 139)
		note := fmt.Sprintf("Total Rows: %d", len(rows))
		if meta.Truncated {
			note += " (capped at max export limit)"
		}
		pdf.CellFormat(180, 5, note, "", 0, "L", false, 0, "")
		pdf.CellFormat(97, 5, fmt.Sprintf("Page %d of {nb}", pdf.PageNo()), "", 0, "R", false, 0, "")
	})

	pdf.AddPage()

	if len(rows) == 0 {
		pdf.SetFont("Helvetica", "", 10)
		pdf.SetTextColor(100, 116, 139)
		pdf.CellFormat(277, 14, "No stock transactions found for the selected filters.", "1", 1, "C", false, 0, "")
	} else {
		pdf.SetFont("Helvetica", "", 7.5)
		pdf.SetDrawColor(226, 232, 240)

		for idx, t := range rows {
			fill := idx%2 == 1
			if fill {
				pdf.SetFillColor(248, 250, 252)
			} else {
				pdf.SetFillColor(255, 255, 255)
			}
			pdf.SetTextColor(15, 23, 42)

			ts := t.ServerTimestamp.In(meta.Timezone).Format("02-01-06 15:04")
			txnType := strings.ToUpper(strings.ReplaceAll(t.TxnType, "_", " "))
			sign := "+"
			if t.Direction == DirOut {
				sign = "-"
			}
			qtyText := fmt.Sprintf("%s%.4g %s", sign, t.Quantity, t.UOM)

			doneBy := strings.TrimSpace(t.UserName)
			if doneBy == "" {
				doneBy = t.UserUsername
			}

			var toParts []string
			if t.IssuedToName != nil && *t.IssuedToName != "" {
				toParts = append(toParts, *t.IssuedToName)
			}
			if t.CostCenterName != nil && *t.CostCenterName != "" {
				toParts = append(toParts, "["+*t.CostCenterName+"]")
			}
			if t.ReasonCode != nil && *t.ReasonCode != "" {
				toParts = append(toParts, "("+*t.ReasonCode+")")
			}
			toText := strings.Join(toParts, " ")
			if toText == "" {
				toText = "-"
			}

			var refParts []string
			if t.BatchNo != nil && *t.BatchNo != "" {
				refParts = append(refParts, *t.BatchNo)
			}
			if t.ReferenceNo != nil && *t.ReferenceNo != "" {
				refParts = append(refParts, *t.ReferenceNo)
			}
			if t.InvoiceNo != nil && *t.InvoiceNo != "" {
				refParts = append(refParts, "Inv:"+*t.InvoiceNo)
			}
			if t.ReversalOf != nil {
				refParts = append(refParts, "REV")
			}
			refText := strings.Join(refParts, " / ")
			if refText == "" {
				refText = "-"
			}

			if meta.IncludePrices {
				valText := "Unpriced"
				if t.Value != nil {
					if t.Rate != nil {
						valText = fmt.Sprintf("Rs.%.2f (%.2f)", *t.Value, *t.Rate)
					} else {
						valText = fmt.Sprintf("Rs.%.2f", *t.Value)
					}
				}
				pdf.CellFormat(30, 6, pdfTrunc(ts, 16), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(26, 6, pdfTrunc(t.GodownName, 16), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(18, 6, pdfTrunc(txnType, 11), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(48, 6, pdfTrunc(t.ItemName, 31), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(22, 6, pdfTrunc(qtyText, 14), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(28, 6, pdfTrunc(valText, 19), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(34, 6, pdfTrunc(doneBy, 21), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(43, 6, pdfTrunc(toText, 27), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(28, 6, pdfTrunc(refText, 18), "1", 1, "L", fill, 0, "")
			} else {
				pdf.CellFormat(32, 6, pdfTrunc(ts, 17), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(28, 6, pdfTrunc(t.GodownName, 17), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(20, 6, pdfTrunc(txnType, 12), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(56, 6, pdfTrunc(t.ItemName, 36), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(25, 6, pdfTrunc(qtyText, 16), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(38, 6, pdfTrunc(doneBy, 24), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(48, 6, pdfTrunc(toText, 31), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(30, 6, pdfTrunc(refText, 19), "1", 1, "L", fill, 0, "")
			}
		}
	}

	tmpPath := outPath + ".tmp"
	if err := pdf.OutputFileAndClose(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write pdf: %w", err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("finalize pdf: %w", err)
	}
	return nil
}

func pdfClean(s string) string {
	s = strings.ReplaceAll(s, "₹", "Rs.")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 32 && r <= 126 {
			b.WriteRune(r)
		} else if r >= 160 && r <= 255 {
			b.WriteRune(r)
		} else if r == '\t' {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

func pdfTrunc(s string, maxChars int) string {
	cleaned := pdfClean(s)
	if cleaned == "" {
		return "-"
	}
	runes := []rune(cleaned)
	if len(runes) <= maxChars {
		return cleaned
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	return string(runes[:maxChars-2]) + ".."
}

type balancesPDFMeta struct {
	CompanyName   string
	GodownLabel   string
	FilterSummary string
	GeneratedAt   time.Time
	Timezone      *time.Location
	IncludePrices bool
}

func renderBalancesPDF(rows []*StockBalance, meta balancesPDFMeta) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetMargins(10, 12, 10)
	pdf.SetAutoPageBreak(true, 14)
	pdf.AliasNbPages("")

	var totalValue float64
	lowCount := 0
	for _, b := range rows {
		totalValue += b.ValueOnHand
		if b.IsLowStock {
			lowCount++
		}
	}

	drawTableHeader := func() {
		pdf.SetFillColor(241, 245, 249)
		pdf.SetTextColor(30, 41, 59)
		pdf.SetDrawColor(203, 213, 225)
		pdf.SetFont("Helvetica", "B", 8)

		if meta.IncludePrices {
			headers := []struct {
				w float64
				t string
				a string
			}{
				{38, "Godown", "L"},
				{96, "Item", "L"},
				{34, "QR Token", "L"},
				{30, "Qty On Hand", "R"},
				{25, "Reorder Pt", "R"},
				{32, "Value (Rs.)", "R"},
				{22, "Status", "C"},
			}
			for _, h := range headers {
				pdf.CellFormat(h.w, 6.5, h.t, "1", 0, h.a, true, 0, "")
			}
		} else {
			headers := []struct {
				w float64
				t string
				a string
			}{
				{45, "Godown", "L"},
				{112, "Item", "L"},
				{38, "QR Token", "L"},
				{32, "Qty On Hand", "R"},
				{26, "Reorder Pt", "R"},
				{24, "Status", "C"},
			}
			for _, h := range headers {
				pdf.CellFormat(h.w, 6.5, h.t, "1", 0, h.a, true, 0, "")
			}
		}
		pdf.Ln(-1)
	}

	pdf.SetHeaderFunc(func() {
		pdf.SetFont("Helvetica", "B", 13)
		pdf.SetTextColor(15, 23, 42)
		title := "Current Stock Balance Report"
		if meta.CompanyName != "" {
			title = pdfClean(meta.CompanyName) + " - Current Stock Items"
		}
		pdf.CellFormat(185, 6.5, title, "", 0, "L", false, 0, "")

		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(71, 85, 105)
		pdf.CellFormat(92, 6.5, "Generated: "+meta.GeneratedAt.In(meta.Timezone).Format("02 Jan 2006 15:04"), "", 1, "R", false, 0, "")

		pdf.SetFont("Helvetica", "", 8.5)
		pdf.CellFormat(150, 5, "Godown: "+pdfClean(meta.GodownLabel), "", 0, "L", false, 0, "")
		pdf.CellFormat(127, 5, "Filter: "+pdfClean(meta.FilterSummary), "", 1, "R", false, 0, "")
		pdf.Ln(2)
		drawTableHeader()
	})

	pdf.SetFooterFunc(func() {
		pdf.SetY(-11)
		pdf.SetFont("Helvetica", "I", 8)
		pdf.SetTextColor(100, 116, 139)
		summary := fmt.Sprintf("Total Items: %d  |  Low Stock: %d", len(rows), lowCount)
		if meta.IncludePrices {
			summary += fmt.Sprintf("  |  Total Value: Rs.%.2f", totalValue)
		}
		pdf.CellFormat(190, 5, summary, "", 0, "L", false, 0, "")
		pdf.CellFormat(87, 5, fmt.Sprintf("Page %d of {nb}", pdf.PageNo()), "", 0, "R", false, 0, "")
	})

	pdf.AddPage()

	if len(rows) == 0 {
		pdf.SetFont("Helvetica", "", 10)
		pdf.SetTextColor(100, 116, 139)
		pdf.CellFormat(277, 14, "No stock items found for the selected filter.", "1", 1, "C", false, 0, "")
	} else {
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetDrawColor(226, 232, 240)

		for idx, b := range rows {
			fill := idx%2 == 1
			if fill {
				pdf.SetFillColor(248, 250, 252)
			} else {
				pdf.SetFillColor(255, 255, 255)
			}
			pdf.SetTextColor(15, 23, 42)

			qtyText := fmt.Sprintf("%.4g %s", b.QtyOnHand, b.BaseUOM)
			reorderText := fmt.Sprintf("%.4g", b.ReorderPoint)
			statusText := "OK"
			if b.IsLowStock {
				statusText = "LOW"
			}

			if meta.IncludePrices {
				valText := fmt.Sprintf("Rs.%.2f", b.ValueOnHand)
				pdf.CellFormat(38, 6, pdfTrunc(b.GodownName, 23), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(96, 6, pdfTrunc(b.ItemName, 60), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(34, 6, pdfTrunc(b.QRToken, 20), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(30, 6, pdfTrunc(qtyText, 18), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(25, 6, pdfTrunc(reorderText, 14), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(32, 6, pdfTrunc(valText, 18), "1", 0, "R", fill, 0, "")
				if b.IsLowStock {
					pdf.SetTextColor(185, 28, 28)
				} else {
					pdf.SetTextColor(4, 120, 87)
				}
				pdf.CellFormat(22, 6, statusText, "1", 1, "C", fill, 0, "")
			} else {
				pdf.CellFormat(45, 6, pdfTrunc(b.GodownName, 28), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(112, 6, pdfTrunc(b.ItemName, 70), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(38, 6, pdfTrunc(b.QRToken, 22), "1", 0, "L", fill, 0, "")
				pdf.CellFormat(32, 6, pdfTrunc(qtyText, 18), "1", 0, "R", fill, 0, "")
				pdf.CellFormat(26, 6, pdfTrunc(reorderText, 14), "1", 0, "R", fill, 0, "")
				if b.IsLowStock {
					pdf.SetTextColor(185, 28, 28)
				} else {
					pdf.SetTextColor(4, 120, 87)
				}
				pdf.CellFormat(24, 6, statusText, "1", 1, "C", fill, 0, "")
			}
		}
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("render balances pdf: %w", err)
	}
	return buf.Bytes(), nil
}
