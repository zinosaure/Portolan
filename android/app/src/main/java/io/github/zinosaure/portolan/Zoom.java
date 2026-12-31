package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;

import org.mozilla.geckoview.GeckoRuntime;

/** The size of the text in all pages, kept from one start to the next. */
final class Zoom {
    private static final int LEAST = 70, MOST = 200, STEP = 10;

    private static SharedPreferences saved(Context context) {
        return context.getSharedPreferences("browser", Context.MODE_PRIVATE);
    }

    static int percent(Context context) {
        return saved(context).getInt("zoom", 100);
    }

    static void apply(Context context, GeckoRuntime runtime) {
        runtime.getSettings().setAutomaticFontSizeAdjustment(false);
        runtime.getSettings().setFontSizeFactor(percent(context) / 100f);
    }

    static void change(Context context, GeckoRuntime runtime, int steps) {
        int percent = steps == 0 ? 100 : Math.max(LEAST, Math.min(MOST, percent(context) + steps * STEP));
        saved(context).edit().putInt("zoom", percent).apply();
        apply(context, runtime);
    }
}
