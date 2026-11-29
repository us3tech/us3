package main

// The resources are the icon, the version info (description only, the
// number comes from the release build, docs/release-design.md §3.3; Windows
// ignores the whole block without a FileVersion string, hence "dev") and a
// manifest that makes turbine.exe a console program that gets no console from
// Explorer (docs/desktop-design.md §2.4). go-winres reads them from
// winres/winres.json; its simply command cannot take a manifest file. The
// .syso files are checked in, so a plain go build on Windows has them too;
// Go links them for GOOS=windows only.
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64 --out rsrc
