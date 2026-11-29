# Windows MSI

One per-user MSI per tool (WiX Toolset v5). No elevation; files go to
`%LocalAppData%\Programs\<tool>`. The programs create their own Start menu
entries and handlers on first start, so the MSI ships none. On uninstall it
runs `<tool>.exe cleanup` before the files are removed.

The `UpgradeCode` in each `.wxs` is fixed forever; the version comes from
`-d Version`. A same-version reinstall counts as an upgrade, so
`0.1.0-beta.2` installs over `0.1.0-beta.1` (both are ProductVersion `0.1.0`).

## Build locally (Windows)

```powershell
dotnet tool install --global wix --version 5.0.2
go build -o dist\turbine.exe ./cmd/turbine
wix build build\windows\turbine.wxs -arch x64 -d Version=0.1.0 -d Bin=dist\turbine.exe -o turbine-0.1.0-beta.1-windows-amd64.msi
```

Use `-arch arm64` with an arm64 executable for the arm64 package. The same
works for `pmpwrk.wxs` (`./cmd/pumpwerk`).

Install silently with `msiexec /i <file>.msi /qn`; add `LAUNCH=0` to skip the
first start. The `msi-smoke` workflow exercises install, reinstall, register
and uninstall.
