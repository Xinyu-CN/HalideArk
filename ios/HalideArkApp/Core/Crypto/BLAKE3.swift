import Foundation

// Pure-Swift 6 streaming implementation of the official BLAKE3 cryptographic hash function.
// Reference specification: https://github.com/BLAKE3-team/BLAKE3-specs/blob/master/blake3.pdf

public struct BLAKE3Hasher: Sendable {
    private static let blockLen = 64
    private static let chunkLen = 1024
    private static let outLen = 32

    private static let flagChunkStart: UInt32 = 1 << 0
    private static let flagChunkEnd: UInt32 = 1 << 1
    private static let flagParent: UInt32 = 1 << 2
    private static let flagRoot: UInt32 = 1 << 3

    private static let iv: Words8 = Words8(
        0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A,
        0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19
    )

    private struct Words8: Sendable {
        var w0: UInt32
        var w1: UInt32
        var w2: UInt32
        var w3: UInt32
        var w4: UInt32
        var w5: UInt32
        var w6: UInt32
        var w7: UInt32

        @inline(__always)
        init(
            _ w0: UInt32, _ w1: UInt32, _ w2: UInt32, _ w3: UInt32,
            _ w4: UInt32, _ w5: UInt32, _ w6: UInt32, _ w7: UInt32
        ) {
            self.w0 = w0
            self.w1 = w1
            self.w2 = w2
            self.w3 = w3
            self.w4 = w4
            self.w5 = w5
            self.w6 = w6
            self.w7 = w7
        }
    }

    private struct Words16: Sendable {
        var m0: UInt32
        var m1: UInt32
        var m2: UInt32
        var m3: UInt32
        var m4: UInt32
        var m5: UInt32
        var m6: UInt32
        var m7: UInt32
        var m8: UInt32
        var m9: UInt32
        var m10: UInt32
        var m11: UInt32
        var m12: UInt32
        var m13: UInt32
        var m14: UInt32
        var m15: UInt32

        @inline(__always)
        init(
            _ m0: UInt32, _ m1: UInt32, _ m2: UInt32, _ m3: UInt32,
            _ m4: UInt32, _ m5: UInt32, _ m6: UInt32, _ m7: UInt32,
            _ m8: UInt32, _ m9: UInt32, _ m10: UInt32, _ m11: UInt32,
            _ m12: UInt32, _ m13: UInt32, _ m14: UInt32, _ m15: UInt32
        ) {
            self.m0 = m0; self.m1 = m1; self.m2 = m2; self.m3 = m3
            self.m4 = m4; self.m5 = m5; self.m6 = m6; self.m7 = m7
            self.m8 = m8; self.m9 = m9; self.m10 = m10; self.m11 = m11
            self.m12 = m12; self.m13 = m13; self.m14 = m14; self.m15 = m15
        }

        @inline(__always)
        init(left: Words8, right: Words8) {
            self.m0 = left.w0; self.m1 = left.w1; self.m2 = left.w2; self.m3 = left.w3
            self.m4 = left.w4; self.m5 = left.w5; self.m6 = left.w6; self.m7 = left.w7
            self.m8 = right.w0; self.m9 = right.w1; self.m10 = right.w2; self.m11 = right.w3
            self.m12 = right.w4; self.m13 = right.w5; self.m14 = right.w6; self.m15 = right.w7
        }

        @inline(__always)
        init(littleEndianBytes block: [UInt8]) {
            @inline(__always)
            func loadLE(_ offset: Int) -> UInt32 {
                UInt32(block[offset])
                    | (UInt32(block[offset + 1]) << 8)
                    | (UInt32(block[offset + 2]) << 16)
                    | (UInt32(block[offset + 3]) << 24)
            }
            self.m0 = loadLE(0); self.m1 = loadLE(4); self.m2 = loadLE(8); self.m3 = loadLE(12)
            self.m4 = loadLE(16); self.m5 = loadLE(20); self.m6 = loadLE(24); self.m7 = loadLE(28)
            self.m8 = loadLE(32); self.m9 = loadLE(36); self.m10 = loadLE(40); self.m11 = loadLE(44)
            self.m12 = loadLE(48); self.m13 = loadLE(52); self.m14 = loadLE(56); self.m15 = loadLE(60)
        }
    }

    private struct Output: Sendable {
        let inputChainingValue: Words8
        let blockWords: Words16
        let counter: UInt64
        let blockLen: UInt32
        let flags: UInt32

        @inline(__always)
        func chainingValue() -> Words8 {
            let full = BLAKE3Hasher.compress(
                chainingValue: inputChainingValue,
                blockWords: blockWords,
                counter: counter,
                blockLen: blockLen,
                flags: flags
            )
            return Words8(full.m0, full.m1, full.m2, full.m3, full.m4, full.m5, full.m6, full.m7)
        }

        func rootOutputBytes(length: Int = 32) -> Data {
            var out = [UInt8](repeating: 0, count: length)
            var outOffset = 0
            var outputBlockCounter: UInt64 = 0
            while outOffset < length {
                let words = BLAKE3Hasher.compress(
                    chainingValue: inputChainingValue,
                    blockWords: blockWords,
                    counter: outputBlockCounter,
                    blockLen: blockLen,
                    flags: flags | BLAKE3Hasher.flagRoot
                )
                let blockArr: [UInt32] = [
                    words.m0, words.m1, words.m2, words.m3,
                    words.m4, words.m5, words.m6, words.m7,
                    words.m8, words.m9, words.m10, words.m11,
                    words.m12, words.m13, words.m14, words.m15
                ]
                for word in blockArr {
                    if outOffset >= length { break }
                    var le = word.littleEndian
                    withUnsafeBytes(of: &le) { raw in
                        for b in raw {
                            if outOffset >= length { break }
                            out[outOffset] = b
                            outOffset += 1
                        }
                    }
                }
                outputBlockCounter += 1
            }
            return Data(out)
        }
    }

    private struct ChunkState: Sendable {
        var chainingValue: Words8
        var chunkCounter: UInt64
        var block: [UInt8]
        var blockLen: Int
        var blocksCompressed: UInt8
        let flags: UInt32

        init(keyWords: Words8, chunkCounter: UInt64, flags: UInt32) {
            self.chainingValue = keyWords
            self.chunkCounter = chunkCounter
            self.block = [UInt8](repeating: 0, count: BLAKE3Hasher.blockLen)
            self.blockLen = 0
            self.blocksCompressed = 0
            self.flags = flags
        }

        @inline(__always)
        var len: Int {
            Int(blocksCompressed) * BLAKE3Hasher.blockLen + blockLen
        }

        @inline(__always)
        var startFlag: UInt32 {
            blocksCompressed == 0 ? BLAKE3Hasher.flagChunkStart : 0
        }

        mutating func update(_ base: UnsafeRawPointer, count: Int) {
            var offset = 0
            while offset < count {
                if blockLen == BLAKE3Hasher.blockLen {
                    let blockWords = Words16(littleEndianBytes: block)
                    let full = BLAKE3Hasher.compress(
                        chainingValue: chainingValue,
                        blockWords: blockWords,
                        counter: chunkCounter,
                        blockLen: UInt32(BLAKE3Hasher.blockLen),
                        flags: flags | startFlag
                    )
                    chainingValue = Words8(
                        full.m0, full.m1, full.m2, full.m3,
                        full.m4, full.m5, full.m6, full.m7
                    )
                    blocksCompressed += 1
                    for i in 0..<BLAKE3Hasher.blockLen {
                        block[i] = 0
                    }
                    blockLen = 0
                }

                let want = BLAKE3Hasher.blockLen - blockLen
                let take = min(want, count - offset)
                let src = base.advanced(by: offset).assumingMemoryBound(to: UInt8.self)
                for i in 0..<take {
                    block[blockLen + i] = src[i]
                }
                blockLen += take
                offset += take
            }
        }

        func output() -> Output {
            let blockWords = Words16(littleEndianBytes: block)
            return Output(
                inputChainingValue: chainingValue,
                blockWords: blockWords,
                counter: chunkCounter,
                blockLen: UInt32(blockLen),
                flags: flags | startFlag | BLAKE3Hasher.flagChunkEnd
            )
        }
    }

    private var chunkState: ChunkState
    private let keyWords: Words8
    private var cvStack: [Words8]
    private let flags: UInt32

    public init() {
        self.keyWords = Self.iv
        self.flags = 0
        self.chunkState = ChunkState(keyWords: Self.iv, chunkCounter: 0, flags: 0)
        self.cvStack = []
        self.cvStack.reserveCapacity(54)
    }

    public mutating func update(_ data: UnsafeRawBufferPointer) {
        guard let base = data.baseAddress, data.count > 0 else { return }
        var offset = 0
        let total = data.count
        while offset < total {
            if chunkState.len == Self.chunkLen {
                let chunkCV = chunkState.output().chainingValue()
                let totalChunks = chunkState.chunkCounter + 1
                addChunkChainingValue(chunkCV, totalChunks: totalChunks)
                chunkState = ChunkState(keyWords: keyWords, chunkCounter: totalChunks, flags: flags)
            }
            let want = Self.chunkLen - chunkState.len
            let take = min(want, total - offset)
            chunkState.update(base.advanced(by: offset), count: take)
            offset += take
        }
    }

    public mutating func update(_ data: Data) {
        data.withUnsafeBytes { raw in
            update(raw)
        }
    }

    public func finalize() -> Data {
        finalize(outputLength: Self.outLen)
    }

    public func finalize(outputLength: Int) -> Data {
        var output = chunkState.output()
        var parentNodesRemaining = cvStack.count
        while parentNodesRemaining > 0 {
            parentNodesRemaining -= 1
            output = parentOutput(
                leftChildCV: cvStack[parentNodesRemaining],
                rightChildCV: output.chainingValue()
            )
        }
        return output.rootOutputBytes(length: outputLength)
    }

    public func finalizeHex() -> String {
        let digest = finalize()
        let hexDigits: [UInt8] = Array("0123456789abcdef".utf8)
        var chars = [UInt8](repeating: 0, count: digest.count * 2)
        for (i, byte) in digest.enumerated() {
            chars[i * 2] = hexDigits[Int(byte >> 4)]
            chars[i * 2 + 1] = hexDigits[Int(byte & 0x0F)]
        }
        return String(decoding: chars, as: UTF8.self)
    }

    private mutating func addChunkChainingValue(_ newCV: Words8, totalChunks: UInt64) {
        var cv = newCV
        var total = totalChunks
        while (total & 1) == 0 {
            let left = cvStack.removeLast()
            cv = parentOutput(leftChildCV: left, rightChildCV: cv).chainingValue()
            total >>= 1
        }
        cvStack.append(cv)
    }

    @inline(__always)
    private func parentOutput(leftChildCV: Words8, rightChildCV: Words8) -> Output {
        Output(
            inputChainingValue: keyWords,
            blockWords: Words16(left: leftChildCV, right: rightChildCV),
            counter: 0,
            blockLen: UInt32(Self.blockLen),
            flags: Self.flagParent | flags
        )
    }

    @inline(__always)
    private static func rotr32(_ x: UInt32, _ n: UInt32) -> UInt32 {
        (x &>> n) | (x &<< (32 &- n))
    }

    @inline(__always)
    private static func g(
        _ a: inout UInt32,
        _ b: inout UInt32,
        _ c: inout UInt32,
        _ d: inout UInt32,
        _ mx: UInt32,
        _ my: UInt32
    ) {
        a = a &+ b &+ mx
        d = rotr32(d ^ a, 16)
        c = c &+ d
        b = rotr32(b ^ c, 12)
        a = a &+ b &+ my
        d = rotr32(d ^ a, 8)
        c = c &+ d
        b = rotr32(b ^ c, 7)
    }

    @inline(__always)
    private static func compress(
        chainingValue cv: Words8,
        blockWords m: Words16,
        counter: UInt64,
        blockLen: UInt32,
        flags: UInt32
    ) -> Words16 {
        var s0 = cv.w0; var s1 = cv.w1; var s2 = cv.w2; var s3 = cv.w3
        var s4 = cv.w4; var s5 = cv.w5; var s6 = cv.w6; var s7 = cv.w7
        var s8 = iv.w0; var s9 = iv.w1; var s10 = iv.w2; var s11 = iv.w3
        var s12 = UInt32(truncatingIfNeeded: counter)
        var s13 = UInt32(truncatingIfNeeded: counter >> 32)
        var s14 = blockLen
        var s15 = flags

        var m0 = m.m0; var m1 = m.m1; var m2 = m.m2; var m3 = m.m3
        var m4 = m.m4; var m5 = m.m5; var m6 = m.m6; var m7 = m.m7
        var m8 = m.m8; var m9 = m.m9; var m10 = m.m10; var m11 = m.m11
        var m12 = m.m12; var m13 = m.m13; var m14 = m.m14; var m15 = m.m15

        // 7 rounds with official MSG_PERMUTATION = [2, 6, 3, 10, 7, 0, 4, 13, 1, 11, 12, 5, 9, 14, 15, 8]
        for round in 0..<7 {
            // Columns
            g(&s0, &s4, &s8, &s12, m0, m1)
            g(&s1, &s5, &s9, &s13, m2, m3)
            g(&s2, &s6, &s10, &s14, m4, m5)
            g(&s3, &s7, &s11, &s15, m6, m7)
            // Diagonals
            g(&s0, &s5, &s10, &s15, m8, m9)
            g(&s1, &s6, &s11, &s12, m10, m11)
            g(&s2, &s7, &s8, &s13, m12, m13)
            g(&s3, &s4, &s9, &s14, m14, m15)

            if round < 6 {
                let p0 = m2; let p1 = m6; let p2 = m3; let p3 = m10
                let p4 = m7; let p5 = m0; let p6 = m4; let p7 = m13
                let p8 = m1; let p9 = m11; let p10 = m12; let p11 = m5
                let p12 = m9; let p13 = m14; let p14 = m15; let p15 = m8
                m0 = p0; m1 = p1; m2 = p2; m3 = p3
                m4 = p4; m5 = p5; m6 = p6; m7 = p7
                m8 = p8; m9 = p9; m10 = p10; m11 = p11
                m12 = p12; m13 = p13; m14 = p14; m15 = p15
            }
        }

        s0 ^= s8; s8 ^= cv.w0
        s1 ^= s9; s9 ^= cv.w1
        s2 ^= s10; s10 ^= cv.w2
        s3 ^= s11; s11 ^= cv.w3
        s4 ^= s12; s12 ^= cv.w4
        s5 ^= s13; s13 ^= cv.w5
        s6 ^= s14; s14 ^= cv.w6
        s7 ^= s15; s15 ^= cv.w7

        return Words16(
            s0, s1, s2, s3, s4, s5, s6, s7,
            s8, s9, s10, s11, s12, s13, s14, s15
        )
    }
}

public enum BLAKE3 {
    public static func hash(data: Data) -> String {
        var hasher = BLAKE3Hasher()
        hasher.update(data)
        return hasher.finalizeHex()
    }

    public static func hashFile(at url: URL, chunkSize: Int = 262_144) throws -> (hex: String, size: Int64) {
        let effectiveChunkSize = max(4096, chunkSize)
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }

        var hasher = BLAKE3Hasher()
        var totalSize: Int64 = 0

        while true {
            try Task.checkCancellation()
            let bytesRead: Int = try autoreleasepool {
                guard let chunk = try handle.read(upToCount: effectiveChunkSize), !chunk.isEmpty else {
                    return 0
                }
                hasher.update(chunk)
                return chunk.count
            }
            if bytesRead == 0 {
                break
            }
            totalSize += Int64(bytesRead)
        }

        return (hasher.finalizeHex(), totalSize)
    }
}
