import CryptoKit

/// OAEP is the EME-OAEP encoding of RFC 8017 §7.1.1 (step 2) with SHA-256 as the hash and MGF1 with SHA-256 as the mask
/// generation function: what WebCrypto's RSA-OAEP with hash SHA-256 and Go's rsa.EncryptOAEP(sha256.New(), …) do before
/// the RSA primitive.
enum OAEP {
    /// hLen: the length of a SHA-256 hash.
    static let hashLength = SHA256.byteCount

    /// encode gives EM = 0x00 || maskedSeed || maskedDB, k bytes, for message under label with seed:
    ///
    ///     DB         = lHash || PS || 0x01 || M     lHash = SHA-256(label), PS = zeros, k − hLen − 1 bytes in all
    ///     maskedDB   = DB ⊕ MGF1(seed, k − hLen − 1)
    ///     maskedSeed = seed ⊕ MGF1(maskedDB, hLen)
    ///
    /// The caller checks the lengths: seed is hLen fresh random bytes, message at most k − 2·hLen − 2 bytes. EM unmasks
    /// to the message without any key, so it is as secret as the message: wipe it after use.
    static func encode(message: [UInt8], label: [UInt8], seed: [UInt8], k: Int) -> [UInt8] {
        precondition(seed.count == hashLength, "OAEP: the seed is not hLen bytes")
        precondition(message.count <= k - 2 * hashLength - 2, "OAEP: the message is too long")

        var db = [UInt8](repeating: 0, count: k - hashLength - 1)
        for (i, byte) in SHA256.hash(data: label).enumerated() {
            db[i] = byte
        }
        let messageStart = db.count - message.count
        db[messageStart - 1] = 0x01
        for (i, byte) in message.enumerated() {
            db[messageStart + i] = byte
        }

        var maskedSeed = seed
        defer {
            wipe(&db)
            wipe(&maskedSeed)
        }
        mgf1XOR(&db, seed: seed) // db is maskedDB from here on
        mgf1XOR(&maskedSeed, seed: db)

        var em = [UInt8]()
        em.reserveCapacity(k) // one buffer, so no partial copy of EM is left behind by a reallocation
        em.append(0x00)
        em.append(contentsOf: maskedSeed)
        em.append(contentsOf: db)
        return em
    }

    /// mgf1XOR xors MGF1 with SHA-256 (RFC 8017 §B.2.1) of seed into out, out.count bytes of it: the hashes
    /// SHA-256(seed || C) for the counter C = 0, 1, 2, … written as 4 big-endian bytes, one after another.
    static func mgf1XOR(_ out: inout [UInt8], seed: [UInt8]) {
        var done = 0
        var counter: UInt32 = 0
        while done < out.count {
            var hash = SHA256()
            hash.update(data: seed)
            hash.update(data: [
                UInt8(truncatingIfNeeded: counter >> 24), UInt8(truncatingIfNeeded: counter >> 16),
                UInt8(truncatingIfNeeded: counter >> 8), UInt8(truncatingIfNeeded: counter),
            ])
            for byte in hash.finalize() where done < out.count {
                out[done] ^= byte
                done += 1
            }
            counter += 1
        }
    }
}
