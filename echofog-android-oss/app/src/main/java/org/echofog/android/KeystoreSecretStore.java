package org.echofog.android;

import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import java.security.GeneralSecurityException;
import java.security.KeyStore;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import mobile.SecretStore;

/**
 * The binding's SecretStore over a key of the Android Keystore. The key cannot be exported and asks
 * for no user authentication: the service must open the account while the phone is locked.
 *
 * <p>Sealing makes the key when there is none. Opening never does: when the key is gone the account
 * file cannot be opened, and that is an error to show, not a reason to start a new account.
 */
final class KeystoreSecretStore implements SecretStore {
    private static final String PROVIDER = "AndroidKeyStore";
    private static final String ALIAS = "echofog.identity.v1";

    @Override
    public byte[] wrap(byte[] secret, byte[] entropy) throws Exception {
        SecretKey key = key();
        if (key == null) {
            key = newKey();
        }
        return SealedBlob.seal(key, secret, entropy);
    }

    @Override
    public byte[] unwrap(byte[] blob, byte[] entropy) throws Exception {
        SecretKey key = key();
        if (key == null) {
            throw new GeneralSecurityException("the keystore key is gone");
        }
        return SealedBlob.open(key, blob, entropy);
    }

    private static SecretKey key() throws Exception {
        KeyStore store = KeyStore.getInstance(PROVIDER);
        store.load(null);
        return (SecretKey) store.getKey(ALIAS, null);
    }

    private static SecretKey newKey() throws GeneralSecurityException {
        KeyGenerator g = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, PROVIDER);
        g.init(new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build());
        return g.generateKey();
    }
}
