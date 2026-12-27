import XCTest
@testable import HalideArkApp

final class BaselineTests: XCTestCase {
    func testFormatHelpers() {
        XCTAssertEqual(HalideFormat.bytes(0), "0 B")
        XCTAssertEqual(HalideFormat.bytes(1536), "1.5 KB")
        XCTAssertEqual(HalideFormat.duration(ms: 84_000), "01:24")
        XCTAssertEqual(HalideFormat.exposure(focal: 50, aperture: 1.4, shutter: "1/250s", iso: 400), "50 mm  f/1.4  1/250s  ISO 400")
    }
}
