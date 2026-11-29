# Homebrew tap for US3

```sh
brew trust --tap us3tech/tap
brew install --cask us3tech/tap/turbine
brew install --cask us3tech/tap/pmpwrk
```

Apple silicon only, macOS 13 (Ventura) or newer. Recent Homebrew versions refuse
casks from third-party taps until the tap is trusted, hence the first line.

The apps are not notarised: on first start open
System Settings > Privacy & Security and click "Open Anyway".

More at <https://us3.tech>.

## Layout of this repository

- `bump.sh`, `turbine.rb.tmpl` and `pmpwrk.rb.tmpl` at the repository root
- `.github/workflows/bump.yml` runs `./bump.sh .` hourly and commits `Casks/`
- `Casks/turbine.rb` and `Casks/pmpwrk.rb` are generated, do not edit them

GitHub pauses scheduled workflows after 60 days without repository activity.
If the casks fall behind, run the `bump` workflow manually.
