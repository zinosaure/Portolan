package io.github.zinosaure.portolan;

import android.app.KeyguardManager;
import android.hardware.biometrics.BiometricManager;
import android.hardware.biometrics.BiometricPrompt;
import android.os.Build;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.SystemClock;
import android.view.View;

import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** A screen on the server's files: asks for the fingerprint or the phone's code, and again after five minutes away. */
abstract class LockedActivity extends BaseActivity {
    private static final long GRACE = 5 * 60_000;
    private static final Set<LockedActivity> shown = new HashSet<>(); // two when the screen is split, or while one takes the place of another
    private static boolean unlocked;
    private static long left; // when the last of them went out of sight

    private boolean asking, started;

    static void lock() {
        unlocked = false;
    }

    /** Called once, when the content may be loaded. */
    abstract void unlocked();

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);

        if (Build.VERSION.SDK_INT >= 33) {
            setRecentsScreenshotEnabled(false);
        }
    }

    @Override
    protected void onStart() {
        super.onStart();
        shown.add(this);

        if (unlocked && left > 0 && SystemClock.elapsedRealtime() - left > GRACE) {
            unlocked = false;
        }

        if (unlocked) {
            enter();
        } else {
            findViewById(android.R.id.content).setVisibility(View.INVISIBLE);
        }
    }

    /** Not before: Android dismisses the prompt of a screen that is not in front yet. */
    @Override
    public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);

        if (focused && !unlocked && !asking && !isFinishing()) {
            ask();
        }
    }

    @Override
    protected void onStop() {
        super.onStop();
        shown.remove(this);

        if (unlocked && shown.isEmpty()) {
            left = SystemClock.elapsedRealtime();
        }
    }

    private void enter() {
        left = 0;
        findViewById(android.R.id.content).setVisibility(View.VISIBLE);

        if (started) {
            return;
        }
        started = true;
        unlocked();
    }

    private void ask() {
        if (!getSystemService(KeyguardManager.class).isDeviceSecure()) {
            asking = true;
            Sheet sheet = new Sheet(this).head(R.drawable.lock, getString(R.string.locked), "").text(getString(R.string.no_lock)).buttons(R.string.ok, () -> { }, 0);
            sheet.setOnDismissListener(dialog -> finish());
            sheet.show();

            return;
        }
        asking = true;
        new BiometricPrompt.Builder(this).setTitle(getString(R.string.locked))
                .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_WEAK | BiometricManager.Authenticators.DEVICE_CREDENTIAL)
                .build().authenticate(new CancellationSignal(), getMainExecutor(), new BiometricPrompt.AuthenticationCallback() {
                    @Override
                    public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult result) {
                        asking = false;
                        unlocked = true;
                        left = SystemClock.elapsedRealtime(); // this one may still be behind the screen for the code, and enters once it is back
                        List.copyOf(shown).stream().filter(one -> !one.isFinishing()).forEach(LockedActivity::enter); // one answer is for all of them
                    }

                    @Override
                    public void onAuthenticationError(int code, CharSequence message) {
                        asking = false;
                        finish();
                    }
                });
    }
}
