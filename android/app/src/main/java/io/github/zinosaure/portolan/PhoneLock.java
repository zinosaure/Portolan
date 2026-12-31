package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Context;
import android.hardware.biometrics.BiometricManager.Authenticators;
import android.hardware.biometrics.BiometricPrompt;
import android.os.CancellationSignal;

/** Asks for the fingerprint or the code of the phone, for one thing that its secure chip then agrees to do. */
final class PhoneLock {
    static boolean exists(Context context) {
        return context.getSystemService(KeyguardManager.class).isDeviceSecure();
    }

    /** What to do can be null: then it is only to know who is there. */
    static void ask(Activity activity, String title, String about, BiometricPrompt.CryptoObject what, Runnable open, Runnable refused) {
        BiometricPrompt.Builder prompt = new BiometricPrompt.Builder(activity).setTitle(title).setSubtitle(about)
                .setAllowedAuthenticators((what == null ? Authenticators.BIOMETRIC_WEAK : Authenticators.BIOMETRIC_STRONG) | Authenticators.DEVICE_CREDENTIAL);
        BiometricPrompt.AuthenticationCallback answer = new BiometricPrompt.AuthenticationCallback() {
            @Override
            public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult result) {
                if (!activity.isDestroyed()) {
                    open.run();
                }
            }

            @Override
            public void onAuthenticationError(int code, CharSequence message) {
                if (!activity.isDestroyed()) {
                    refused.run();
                }
            }
        };

        if (what == null) {
            prompt.build().authenticate(new CancellationSignal(), activity.getMainExecutor(), answer);
        } else {
            prompt.build().authenticate(what, new CancellationSignal(), activity.getMainExecutor(), answer);
        }
    }

    private PhoneLock() {
    }
}
