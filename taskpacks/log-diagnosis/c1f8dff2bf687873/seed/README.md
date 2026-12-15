# inventory

`go run .` reads `stock.json` (SKU to quantity on hand) and `orders.json` (a list of `{sku, qty}`),
fills the orders in file order, and prints one line per order, then a summary, then the stock left.

Each order ends in exactly one of three ways:

| outcome | when | line |
|---|---|---|
| ok | the SKU is in `stock.json` and the stock on hand covers `qty` | `order 1: ok sku=A100 qty=3 left=7` |
| short | the SKU is in `stock.json` but the stock on hand is less than `qty` | `order 2: short sku=B200 want=5 have=2` |
| unknown | the SKU is not in `stock.json` at all | `order 3: unknown sku=Z999` |

- An ok order takes `qty` off the stock. Short and unknown orders change nothing, and they never stop the run.
- A SKU that is in `stock.json` with quantity 0 is known, not unknown.
- After the orders: `summary: filled=<ok> short=<short> unknown=<unknown>`, then
  `stock: ` followed by every SKU of `stock.json` in alphabetical order as `sku=quantity`, separated by spaces.
