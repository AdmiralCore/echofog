package org.echofog.android;

import java.security.GeneralSecurityException;
import javax.crypto.SecretKey;

/** Stub: the tests come first. */
final class SealedBlob {
    static byte[] seal(SecretKey key, byte[] secret, byte[] entropy) throws GeneralSecurityException {
        return secret;
    }

    static byte[] open(SecretKey key, byte[] blob, byte[] entropy) throws GeneralSecurityException {
        return blob;
    }
}
