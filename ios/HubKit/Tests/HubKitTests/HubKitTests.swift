import HubKit
import Testing

@Suite("HubKit")
struct HubKitTests {
    @Test func thePackageLinks() {
        #expect(HubKit.name == "HubKit")
    }
}
