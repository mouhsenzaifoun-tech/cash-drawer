# Cash Drawer

A small Windows app that opens a cash drawer connected to a receipt printer.

## Use

1. Connect the drawer cable to the printer's drawer (DK) port and turn the printer on.
2. Run `CashDrawer.exe`.
3. Choose the printer and press **OPEN DRAWER**.

If nothing happens, try another drawer command (pin 5, or Star printers).

## Download

- **Latest build:** open the **Actions** tab, select the newest successful run, and
  download `CashDrawer-windows` (GitHub sign-in required).
- **Releases:** push a tag such as `v1.0.0` to publish the `.exe` files on the
  **Releases** page.

## Build on your own PC

Install [Go](https://go.dev/dl/), then run:

    go build -ldflags "-H windowsgui -s -w" -o CashDrawer.exe .
