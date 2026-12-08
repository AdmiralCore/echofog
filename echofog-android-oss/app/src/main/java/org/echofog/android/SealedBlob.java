package org.echofog.android;

import java.security.GeneralSecurityException;
import javax.crypto.Cipher;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/**
 * A secret sealed with AES-GCM: {version, IV length, IV, ciphertext and tag}. The entropy of the
 * binding is the additional data, so a blob sealed for one purpose does not open for another. The
 * cipher picks the IV itself, as a key of the Android Keystore requires.
 */
final class SealedBlob {
    private static final byte VERSION = 1;
    private static final int IV = 12;
    private static final int TAG_BITS = 128;
    private static final String CIPHER = "AES/GCM/NoPadding";

    private SealedBlob() {}

    static byte[] seal(SecretKey key, byte[] secret, byte[] entropy) throws GeneralSecurityException {
        Cipher c = Cipher.getInstance(CIPHER);
        c.init(Cipher.ENCRYPT_MODE, key);
        c.updateAAD(entropy);
        byte[] sealed = c.doFinal(secret);
        byte[] iv = c.getIV();
        if (iv == null || iv.length != IV) {
            throw new GeneralSecurityException("unexpected IV of the cipher");
        }
        byte[] out = new byte[2 + IV + sealed.length];
        out[0] = VERSION;
        out[1] = IV;
        System.arraycopy(iv, 0, out, 2, IV);
        System.arraycopy(sealed, 0, out, 2 + IV, sealed.length);
        return out;
    }

    static byte[] open(SecretKey key, byte[] blob, byte[] entropy) throws GeneralSecurityException {
        if (blob == null || blob.length < 2 + IV + TAG_BITS / 8 || blob[0] != VERSION || blob[1] != IV) {
            throw new GeneralSecurityException("not a sealed secret");
        }
        Cipher c = Cipher.getInstance(CIPHER);
        c.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(TAG_BITS, blob, 2, IV));
        c.updateAAD(entropy);
        return c.doFinal(blob, 2 + IV, blob.length - 2 - IV);
    }
}
