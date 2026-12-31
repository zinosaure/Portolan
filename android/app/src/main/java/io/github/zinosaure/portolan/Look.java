package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.UiModeManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.graphics.Typeface;
import android.os.Build;
import android.util.TypedValue;

/** The look chosen in the settings: three of them, each light and dark (values/styles.xml, palette.xml). */
enum Look {
    CONTROL(R.style.LookControl, R.string.look_control, R.string.look_control_about),
    TILES(R.style.LookTiles, R.string.look_tiles, R.string.look_tiles_about),
    RESUME(R.style.LookResume, R.string.look_resume, R.string.look_resume_about);

    final int style, title, about;

    Look(int style, int title, int about) {
        this.style = style;
        this.title = title;
        this.about = about;
    }

    private static SharedPreferences saved(Context context) {
        return context.getSharedPreferences("look", Context.MODE_PRIVATE);
    }

    static Look current(Context context) {
        try {
            return valueOf(saved(context).getString("look", RESUME.name()));
        } catch (IllegalArgumentException e) {
            return RESUME;
        }
    }

    void choose(Context context) {
        saved(context).edit().putString("look", name()).apply();
    }

    /** Before the content is built. */
    static Look apply(Activity activity) {
        Look look = current(activity);
        activity.setTheme(look.style);

        return look;
    }

    /** UiModeManager.MODE_NIGHT_AUTO follows Android. Kept by the system itself. */
    static void setNight(Context context, int mode) {
        saved(context).edit().putInt("night", mode).apply();

        if (Build.VERSION.SDK_INT >= 31) {
            context.getSystemService(UiModeManager.class).setApplicationNightMode(mode);
        }
    }

    static int night(Context context) {
        return saved(context).getInt("night", UiModeManager.MODE_NIGHT_AUTO);
    }

    static int color(Context context, int attribute) {
        TypedValue value = new TypedValue();
        context.getTheme().resolveAttribute(attribute, value, true);

        return value.data;
    }

    static float radius(Context context) {
        TypedValue value = new TypedValue();
        context.getTheme().resolveAttribute(R.attr.look_radius, value, true);

        return value.getDimension(context.getResources().getDisplayMetrics());
    }

    /** Asked for by name: some makers put their own font wherever the theme's is used. */
    static Typeface font(Context context, int attribute, int weight) {
        TypedValue value = new TypedValue();
        context.getTheme().resolveAttribute(attribute, value, true);

        return Typeface.create(context.getResources().getFont(value.resourceId), weight, false);
    }
}
