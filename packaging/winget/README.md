# winget

winget packages live in [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs).
After a release is published, submit it with Microsoft's `wingetcreate` tool
(run on Windows):

```powershell
winget install wingetcreate
wingetcreate new https://github.com/usamagulzar/LiberationDPI/releases/download/v2.0.0/LiberationDPI-windows-amd64.exe
```

Use these values when it asks:

| Field | Value |
| --- | --- |
| PackageIdentifier | `UsamaGulzar.LiberationDPI` |
| Publisher | Usama Gulzar |
| PackageName | LiberationDPI |
| License | MIT |
| InstallerType | `portable` |
| Commands | `LiberationDPI` |

For later versions: `wingetcreate update UsamaGulzar.LiberationDPI --version X.Y.Z --urls <new exe URL> --submit`.
