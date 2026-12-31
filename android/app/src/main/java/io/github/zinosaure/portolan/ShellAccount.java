package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;
import android.hardware.biometrics.BiometricPrompt;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyFactory;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.PublicKey;
import java.security.Signature;
import java.security.interfaces.ECPublicKey;
import java.security.spec.ECGenParameterSpec;
import java.security.spec.MGF1ParameterSpec;
import java.security.spec.X509EncodedKeySpec;
import java.util.HashSet;
import java.util.Set;

import javax.crypto.Cipher;
import javax.crypto.spec.OAEPParameterSpec;
import javax.crypto.spec.PSource;

/**
 * Who one is on a server, for its terminal. The password is sealed for a key of the secure chip of the phone, which only opens it once the
 * phone is unlocked for that, each time. The other way in is a key made in that chip, which never leaves it.
 */
final class ShellAccount {
    private static final String STORE = "AndroidKeyStore", SEAL = "RSA/ECB/OAEPWithSHA-256AndMGF1Padding", KIND = "ecdsa-sha2-nistp256";
    private static final OAEPParameterSpec PADDING = new OAEPParameterSpec("SHA-256", "MGF1", MGF1ParameterSpec.SHA1, PSource.PSpecified.DEFAULT);

    private final String id;
    private final SharedPreferences saved;

    ShellAccount(Context context, Server server) {
        id = server.id;
        saved = context.getSharedPreferences("shell-" + id, Context.MODE_PRIVATE);
    }

    String user() {
        return saved.getString("user", "");
    }

    /** Typed by hand, else empty: the server then says where. */
    String host() {
        return saved.getString("host", "");
    }

    int port() {
        return saved.getInt("port", 22);
    }

    void place(String host, int port) {
        saved.edit().putString("host", host).putInt("port", port).apply();
    }

    void user(String user) {
        saved.edit().putString("user", user).apply();
    }

    boolean byKey() {
        return saved.getBoolean("key", false);
    }

    void byKey(boolean key) {
        saved.edit().putBoolean("key", key).apply();
    }

    boolean remembered() {
        return !saved.getString("sealed", "").isEmpty();
    }

    void forgetPassword() {
        saved.edit().remove("sealed").apply();
    }

    /** The machines that were accepted by hand. */
    Set<String> trusted() {
        return new HashSet<>(saved.getStringSet("trusted", Set.of()));
    }

    void trust(byte[] key) {
        Set<String> all = trusted();
        all.add(Base64.encodeToString(key, Base64.NO_WRAP));
        saved.edit().putStringSet("trusted", all).apply();
    }

    /** All of it, with the keys in the chip. */
    void forget() {
        saved.edit().clear().apply();

        try {
            KeyStore store = store();
            store.deleteEntry("shell-" + id);
            store.deleteEntry("shell-key-" + id);
        } catch (GeneralSecurityException | IOException e) {
            throw new IllegalStateException(e);
        }
    }

    private static KeyStore store() throws GeneralSecurityException, IOException {
        KeyStore store = KeyStore.getInstance(STORE);
        store.load(null);

        return store;
    }

    private static void make(String algorithm, KeyGenParameterSpec.Builder what) throws GeneralSecurityException {
        KeyPairGenerator maker = KeyPairGenerator.getInstance(algorithm, STORE);
        maker.initialize(what.setUserAuthenticationRequired(true)
                .setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG | KeyProperties.AUTH_DEVICE_CREDENTIAL).build());
        maker.generateKeyPair();
    }

    /** Sealing asks nothing: only opening does. */
    void remember(byte[] password) throws GeneralSecurityException, IOException {
        String name = "shell-" + id;
        make(KeyProperties.KEY_ALGORITHM_RSA, new KeyGenParameterSpec.Builder(name, KeyProperties.PURPOSE_DECRYPT).setKeySize(2048)
                .setDigests(KeyProperties.DIGEST_SHA256).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_RSA_OAEP));
        PublicKey half = store().getCertificate(name).getPublicKey();
        // Out of the chip, whose rules would otherwise hold for this half too.
        Cipher cipher = Cipher.getInstance(SEAL);
        cipher.init(Cipher.ENCRYPT_MODE, KeyFactory.getInstance(half.getAlgorithm()).generatePublic(new X509EncodedKeySpec(half.getEncoded())), PADDING);
        saved.edit().putString("sealed", Base64.encodeToString(cipher.doFinal(password), Base64.NO_WRAP)).apply();
    }

    /** To hand to the lock of the phone, then to open(). */
    Cipher opener() throws GeneralSecurityException, IOException {
        Cipher cipher = Cipher.getInstance(SEAL);
        cipher.init(Cipher.DECRYPT_MODE, (PrivateKey) store().getKey("shell-" + id, null), PADDING);

        return cipher;
    }

    byte[] open(Cipher unlocked) throws GeneralSecurityException {
        return unlocked.doFinal(Base64.decode(saved.getString("sealed", ""), Base64.NO_WRAP));
    }

    static BiometricPrompt.CryptoObject locked(Cipher cipher) {
        return new BiometricPrompt.CryptoObject(cipher);
    }

    // The key

    boolean hasKey() {
        try {
            return store().containsAlias("shell-key-" + id);
        } catch (GeneralSecurityException | IOException e) {
            throw new IllegalStateException(e);
        }
    }

    void makeKey() throws GeneralSecurityException {
        make(KeyProperties.KEY_ALGORITHM_EC, new KeyGenParameterSpec.Builder("shell-key-" + id, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1")).setDigests(KeyProperties.DIGEST_SHA256));
    }

    Signature signer() throws GeneralSecurityException, IOException {
        Signature signature = Signature.getInstance("SHA256withECDSA");
        signature.initSign((PrivateKey) store().getKey("shell-key-" + id, null));

        return signature;
    }

    /** The half to give away, as SSH writes it. */
    byte[] blob() throws GeneralSecurityException, IOException {
        ECPublicKey half = (ECPublicKey) store().getCertificate("shell-key-" + id).getPublicKey();
        byte[] point = new byte[65];
        point[0] = 4;
        put(half.getW().getAffineX(), point, 1);
        put(half.getW().getAffineY(), point, 33);

        return joined(KIND.getBytes(StandardCharsets.UTF_8), "nistp256".getBytes(StandardCharsets.UTF_8), point);
    }

    /** The line for authorized_keys. */
    String line() throws GeneralSecurityException, IOException {
        return KIND + " " + Base64.encodeToString(blob(), Base64.NO_WRAP) + " portolan";
    }

    private static void put(BigInteger number, byte[] into, int at) {
        byte[] bytes = number.toByteArray(); // with a zero before it, or shorter than it could be
        int from = Math.max(0, bytes.length - 32), size = bytes.length - from;
        System.arraycopy(bytes, from, into, at + 32 - size, size);
    }

    static byte[] joined(byte[]... parts) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();

        for (byte[] part : parts) {
            byte[] size = ByteBuffer.allocate(4).putInt(part.length).array();
            out.write(size, 0, 4);
            out.write(part, 0, part.length);
        }

        return out.toByteArray();
    }

    /** From the way Java writes a signature, a sequence of two numbers, to the way SSH does. */
    static byte[] signature(byte[] der) throws IOException {
        ByteBuffer in = ByteBuffer.wrap(der);
        byte[][] numbers = new byte[2][];

        if (in.get() != 0x30 || (in.get() & 0x80) != 0) { // these ones are always short
            throw new IOException("not a signature");
        }

        for (int i = 0; i < 2; i++) {
            if (in.get() != 2) {
                throw new IOException("not a signature");
            }
            numbers[i] = new byte[in.get()];
            in.get(numbers[i]);
        }

        return joined(KIND.getBytes(StandardCharsets.UTF_8), joined(numbers));
    }
}
