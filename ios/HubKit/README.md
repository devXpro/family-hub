# HubKit

The core of the Family Hub iPhone app, as a Swift package with no UI and no third-party dependencies: the hub's API
client, its models, sign-in and the fakes that tests and previews use. Today it holds only a placeholder; each part
arrives with its own work package.

It builds for iOS 26 and macOS 26, so its tests run on the Mac without a simulator:

```sh
swift test --package-path ios/HubKit
```
