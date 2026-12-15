package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

func load(path string, v any) {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if err := json.Unmarshal(data, v); err != nil {
		fmt.Fprintln(os.Stderr, "error:", path+":", err)
		os.Exit(1)
	}
}

func main() {
	var stock map[string]int
	var orders []Order
	load("stock.json", &stock)
	load("orders.json", &orders)

	w := NewWarehouse(stock)
	counts := map[string]int{}
	for i, o := range orders {
		res := w.Fill(i+1, o)
		counts[res.Status]++
		fmt.Println(res.Line)
	}
	fmt.Printf("summary: filled=%d short=%d unknown=%d\n", counts["ok"], counts["short"], counts["unknown"])

	skus := make([]string, 0, len(stock))
	for sku := range stock {
		skus = append(skus, sku)
	}
	sort.Strings(skus)
	parts := make([]string, 0, len(skus))
	for _, sku := range skus {
		parts = append(parts, fmt.Sprintf("%s=%d", sku, w.stock[sku]))
	}
	fmt.Println("stock: " + strings.Join(parts, " "))
}
