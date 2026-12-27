import CoreGraphics
import Foundation
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

public struct ThumbHashDecoder: ThumbHashDecoding, Sendable {
    public init() {}

    public func decodeRGBA(base64: String) -> (width: Int, height: Int, rgba: [UInt8])? {
        let trimmed = base64.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }

        let padded: String
        let remainder = trimmed.count % 4
        if remainder == 0 {
            padded = trimmed
        } else if remainder == 2 {
            padded = trimmed + "=="
        } else if remainder == 3 {
            padded = trimmed + "="
        } else {
            return nil
        }

        guard let data = Data(base64Encoded: padded), data.count >= 5 else {
            return nil
        }
        let bytes = [UInt8](data)

        let header24 = UInt32(bytes[0]) | (UInt32(bytes[1]) << 8) | (UInt32(bytes[2]) << 16)
        let header16 = UInt16(bytes[3]) | (UInt16(bytes[4]) << 8)

        let lDC = Float(header24 & 63) / 63.0
        let pDC = Float((header24 >> 6) & 63) / 31.5 - 1.0
        let qDC = Float((header24 >> 12) & 63) / 31.5 - 1.0
        let lScale = Float((header24 >> 18) & 31) / 31.0
        let hasAlpha = (header24 >> 23) != 0

        let pScale = Float((header16 >> 3) & 63) / 63.0
        let qScale = Float((header16 >> 9) & 63) / 63.0
        let isLandscape = (header16 >> 15) != 0

        let minorDim = Int(header16 & 7)
        guard minorDim >= 1 else { return nil }
        let majorDim = hasAlpha ? 5 : 7

        let rawLx = isLandscape ? majorDim : minorDim
        let rawLy = isLandscape ? minorDim : majorDim
        let lx = max(3, rawLx)
        let ly = max(3, rawLy)

        let aDC: Float
        let aScale: Float
        let acStart: Int
        if hasAlpha {
            guard bytes.count >= 6 else { return nil }
            aDC = Float(bytes[5] & 15) / 15.0
            aScale = Float(bytes[5] >> 4) / 15.0
            acStart = 6
        } else {
            aDC = 1.0
            aScale = 1.0
            acStart = 5
        }

        var acIndex = 0
        func decodeChannel(nx: Int, ny: Int, scale: Float) -> [Float]? {
            var ac: [Float] = []
            for cy in 0..<ny {
                var cx = cy > 0 ? 0 : 1
                while cx * ny < nx * (ny - cy) {
                    let byteIndex = acStart + (acIndex >> 1)
                    guard byteIndex < bytes.count else { return nil }
                    let nibble = (bytes[byteIndex] >> ((acIndex & 1) << 2)) & 15
                    ac.append((Float(nibble) / 7.5 - 1.0) * scale)
                    acIndex += 1
                    cx += 1
                }
            }
            return ac
        }

        guard let lAC = decodeChannel(nx: lx, ny: ly, scale: lScale),
              let pAC = decodeChannel(nx: 3, ny: 3, scale: pScale * 1.25),
              let qAC = decodeChannel(nx: 3, ny: 3, scale: qScale * 1.25) else {
            return nil
        }

        let aAC: [Float]
        if hasAlpha {
            guard let decoded = decodeChannel(nx: 5, ny: 5, scale: aScale) else {
                return nil
            }
            aAC = decoded
        } else {
            aAC = []
        }

        let ratio = Float(rawLx) / Float(rawLy)
        let width = max(1, Int((ratio > 1.0 ? 32.0 : 32.0 * ratio).rounded()))
        let height = max(1, Int((ratio > 1.0 ? 32.0 / ratio : 32.0).rounded()))

        var rgba = [UInt8](repeating: 0, count: width * height * 4)
        let cxStop = max(lx, hasAlpha ? 5 : 3)
        let cyStop = max(ly, hasAlpha ? 5 : 3)
        var fx = [Float](repeating: 0, count: cxStop)
        var fy = [Float](repeating: 0, count: cyStop)

        for y in 0..<height {
            for cy in 0..<cyStop {
                fy[cy] = cos(Float.pi / Float(height) * (Float(y) + 0.5) * Float(cy))
            }
            for x in 0..<width {
                for cx in 0..<cxStop {
                    fx[cx] = cos(Float.pi / Float(width) * (Float(x) + 0.5) * Float(cx))
                }

                var l = lDC
                var p = pDC
                var q = qDC
                var a = aDC

                var j = 0
                for cy in 0..<ly {
                    let fy2 = fy[cy] * 2.0
                    var cx = cy > 0 ? 0 : 1
                    while cx * ly < lx * (ly - cy) {
                        l += lAC[j] * fx[cx] * fy2
                        j += 1
                        cx += 1
                    }
                }

                j = 0
                for cy in 0..<3 {
                    let fy2 = fy[cy] * 2.0
                    var cx = cy > 0 ? 0 : 1
                    while cx < 3 - cy {
                        let f = fx[cx] * fy2
                        p += pAC[j] * f
                        q += qAC[j] * f
                        j += 1
                        cx += 1
                    }
                }

                if hasAlpha {
                    j = 0
                    for cy in 0..<5 {
                        let fy2 = fy[cy] * 2.0
                        var cx = cy > 0 ? 0 : 1
                        while cx < 5 - cy {
                            a += aAC[j] * fx[cx] * fy2
                            j += 1
                            cx += 1
                        }
                    }
                }

                let b = l - (2.0 / 3.0) * p
                let r = (3.0 * l - b + q) / 2.0
                let g = r - q

                let idx = (y * width + x) * 4
                rgba[idx + 0] = UInt8(max(0.0, min(1.0, r)) * 255.0)
                rgba[idx + 1] = UInt8(max(0.0, min(1.0, g)) * 255.0)
                rgba[idx + 2] = UInt8(max(0.0, min(1.0, b)) * 255.0)
                rgba[idx + 3] = UInt8(max(0.0, min(1.0, a)) * 255.0)
            }
        }

        return (width: width, height: height, rgba: rgba)
    }

    public func decodeImage(base64: String) -> PlatformImage? {
        guard let decoded = decodeRGBA(base64: base64) else { return nil }
        let width = decoded.width
        let height = decoded.height
        let pixelCount = width * height

        var premultiplied = [UInt8](repeating: 0, count: pixelCount * 4)
        for i in 0..<pixelCount {
            let offset = i * 4
            let a = Int(decoded.rgba[offset + 3])
            premultiplied[offset + 0] = UInt8((Int(decoded.rgba[offset + 0]) * a + 127) / 255)
            premultiplied[offset + 1] = UInt8((Int(decoded.rgba[offset + 1]) * a + 127) / 255)
            premultiplied[offset + 2] = UInt8((Int(decoded.rgba[offset + 2]) * a + 127) / 255)
            premultiplied[offset + 3] = UInt8(a)
        }

        let colorSpace = CGColorSpaceCreateDeviceRGB()
        let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue | CGBitmapInfo.byteOrder32Big.rawValue

        let cgImage: CGImage? = premultiplied.withUnsafeMutableBytes { rawBuffer in
            guard let baseAddress = rawBuffer.baseAddress,
                  let context = CGContext(
                      data: baseAddress,
                      width: width,
                      height: height,
                      bitsPerComponent: 8,
                      bytesPerRow: width * 4,
                      space: colorSpace,
                      bitmapInfo: bitmapInfo
                  ) else {
                return nil
            }
            return context.makeImage()
        }

        guard let cgImage else { return nil }
        #if canImport(UIKit)
        return UIImage(cgImage: cgImage)
        #elseif canImport(AppKit)
        return NSImage(cgImage: cgImage, size: NSSize(width: width, height: height))
        #endif
    }
}
