package main

import "fmt"

// Order asks for qty units of one SKU.
type Order struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

// Result is what happened to one order.
type Result struct {
	Status string // "ok", "short" or "unknown"
	Line   string // the line printed for the order
}

// Warehouse tracks the stock on hand and what has been shipped so far.
type Warehouse struct {
	stock   map[string]int
	shipped map[string]int
}

// NewWarehouse starts a warehouse with the given stock on hand.
func NewWarehouse(stock map[string]int) *Warehouse {
	return &Warehouse{stock: stock, shipped: map[string]int{}}
}

// Fill tries to fill order number n from stock.
func (w *Warehouse) Fill(n int, o Order) Result {
	have, known := w.stock[o.SKU]
	if !known {
		return Result{"unknown", fmt.Sprintf("order %d: unknown sku=%s", n, o.SKU)}
	}
	if have < o.Qty {
		return Result{"short", fmt.Sprintf("order %d: short sku=%s want=%d have=%d", n, o.SKU, o.Qty, have)}
	}
	w.stock[o.SKU] = have - o.Qty
	w.shipped[o.SKU] += o.Qty
	return Result{"ok", fmt.Sprintf("order %d: ok sku=%s qty=%d left=%d", n, o.SKU, o.Qty, w.stock[o.SKU])}
}
