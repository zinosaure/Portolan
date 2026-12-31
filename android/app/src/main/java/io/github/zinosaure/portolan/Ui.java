package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.ImageButton;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.List;
import java.util.function.IntConsumer;

/** The pieces every screen is made of, in the colours of the current look. */
final class Ui {
    static int dp(Context context, float value) {
        return Math.round(value * context.getResources().getDisplayMetrics().density);
    }

    static Drawable rounded(Context context, int color, float radius) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(color);
        shape.setCornerRadius(radius);

        return new RippleDrawable(ColorStateList.valueOf(0x33808080), shape, null);
    }

    /** For what one types in: a ripple would stay all the while. */
    static Drawable filled(Context context, int color, float radius) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(Look.color(context, color));
        shape.setCornerRadius(radius);

        return shape;
    }

    static Drawable outlined(Context context, float radius) {
        GradientDrawable shape = new GradientDrawable();
        shape.setStroke(dp(context, 1), Look.color(context, R.attr.look_line));
        shape.setCornerRadius(radius);
        GradientDrawable mask = new GradientDrawable();
        mask.setColor(0xFFFFFFFF);
        mask.setCornerRadius(radius);

        return new RippleDrawable(ColorStateList.valueOf(0x33808080), shape, mask);
    }

    /** A command or the name of a file is shown letter by letter: the fonts would draw "--" as one dash. */
    private static final String APART = "'liga' 0, 'clig' 0, 'calt' 0, 'dlig' 0";

    static TextView text(Context context, CharSequence text, float size, int color, int weight) {
        TextView view = new TextView(context);
        view.setText(text);
        view.setTextSize(size);
        view.setTextColor(Look.color(context, color));
        view.setTypeface(Look.font(context, R.attr.look_body, weight));
        view.setFontFeatureSettings(APART);

        return view;
    }

    static TextView title(Context context, CharSequence text, float size) {
        TextView view = new TextView(context);
        view.setText(text);
        view.setTextSize(size);
        view.setTextColor(Look.color(context, R.attr.look_text));
        view.setTypeface(Look.font(context, R.attr.look_title, 600));
        view.setFontFeatureSettings(APART);
        view.setAccessibilityHeading(true);

        return view;
    }

    static ImageView icon(Context context, int icon, int color, float size) {
        ImageView view = new ImageView(context);
        view.setImageResource(icon);
        view.setImageTintList(ColorStateList.valueOf(Look.color(context, color)));
        view.setLayoutParams(new LinearLayout.LayoutParams(dp(context, size), dp(context, size)));

        return view;
    }

    /** Every button made of an icon has this size, so that they line up from one screen to the next. */
    static final int BUTTON_WIDTH = 46, BUTTON_HEIGHT = 50;

    static ImageButton button(Context context, int icon, int description, View.OnClickListener action) {
        ImageButton button = new ImageButton(context, null, android.R.attr.borderlessButtonStyle);
        button.setImageResource(icon);
        button.setImageTintList(ColorStateList.valueOf(Look.color(context, R.attr.look_text)));
        button.setContentDescription(context.getString(description));
        button.setOnClickListener(action);
        int across = dp(context, (BUTTON_WIDTH - 27) / 2f), down = dp(context, (BUTTON_HEIGHT - 27) / 2f);
        button.setPadding(across, down, across, down);
        button.setScaleType(ImageView.ScaleType.FIT_CENTER);
        button.setMinimumWidth(0);
        button.setLayoutParams(new LinearLayout.LayoutParams(dp(context, BUTTON_WIDTH), dp(context, BUTTON_HEIGHT)));

        return button;
    }

    /** The one main action of a screen. */
    static TextView primary(Context context, int label, Runnable action) {
        TextView button = action(context, label, action);
        button.setTextColor(Look.color(context, R.attr.look_on_accent));
        button.setBackground(rounded(context, Look.color(context, R.attr.look_accent), Look.radius(context)));

        return button;
    }

    /** Another way: its text alone, without a background, so that the main one stands out. */
    static TextView secondary(Context context, int label, Runnable action) {
        TextView button = action(context, label, action);
        button.setTextColor(Look.color(context, R.attr.look_accent));
        button.setBackground(rounded(context, 0, Look.radius(context)));

        return button;
    }

    private static TextView action(Context context, int label, Runnable action) {
        TextView button = text(context, context.getString(label), 16, R.attr.look_text, 600);
        button.setGravity(Gravity.CENTER);
        button.setMinHeight(dp(context, 50));
        button.setPadding(dp(context, 14), 0, dp(context, 14), 0);
        button.setAccessibilityDelegate(asButton);
        button.setOnClickListener(view -> action.run());

        return button;
    }

    static final View.AccessibilityDelegate asButton = new View.AccessibilityDelegate() {
        @Override
        public void onInitializeAccessibilityNodeInfo(View host, android.view.accessibility.AccessibilityNodeInfo info) {
            super.onInitializeAccessibilityNodeInfo(host, info);
            info.setClassName("android.widget.Button");
        }
    };

    /** Something to type in. */
    static EditText field(Context context, String value, String hint) {
        EditText field = new EditText(context);
        field.setSingleLine();
        field.setTextSize(17);
        field.setTypeface(Look.font(context, R.attr.look_body, 500));
        field.setFontFeatureSettings(APART);
        field.setText(value);
        field.setHint(hint);
        field.setBackground(filled(context, R.attr.look_raised, Math.min(Look.radius(context), dp(context, 14))));
        field.setPadding(dp(context, 16), dp(context, 13), dp(context, 16), dp(context, 13));

        return field;
    }

    static LinearLayout column(Context context) {
        LinearLayout column = new LinearLayout(context);
        column.setOrientation(LinearLayout.VERTICAL);

        return column;
    }

    static LinearLayout line(Context context) {
        LinearLayout line = new LinearLayout(context);
        line.setGravity(Gravity.CENTER_VERTICAL);

        return line;
    }

    static LinearLayout.LayoutParams wide(Context context, float above) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(context, above);

        return params;
    }

    static View space(Context context, float height) {
        View view = new View(context);
        view.setLayoutParams(new LinearLayout.LayoutParams(-1, dp(context, height)));

        return view;
    }

    /** Icon, two lines, and something at the end. Filled by fill, so that lists can reuse it. */
    static final class Row extends LinearLayout {
        final ImageView icon;
        final TextView title, detail;
        final FrameLayout end;

        Row(Context context) {
            super(context);
            setGravity(Gravity.CENTER_VERTICAL);
            setMinimumHeight(dp(context, 66));
            setPadding(dp(context, 16), dp(context, 8), dp(context, 6), dp(context, 8));
            FrameLayout holder = new FrameLayout(context);
            boolean tiles = Look.current(context) == Look.TILES;

            if (tiles) {
                holder.setBackground(rounded(context, Look.color(context, R.attr.look_tint), dp(context, 13)));
            }
            icon = Ui.icon(context, R.drawable.file, R.attr.look_accent, 28);
            holder.addView(icon, new FrameLayout.LayoutParams(dp(context, 28), dp(context, 28), Gravity.CENTER));
            addView(holder, new LayoutParams(dp(context, tiles ? 48 : 32), dp(context, tiles ? 48 : 32)));
            LinearLayout texts = column(context);
            texts.setPadding(dp(context, 14), 0, dp(context, 8), 0);
            title = text(context, "", 16, R.attr.look_text, 600);
            detail = text(context, "", 13.5f, R.attr.look_muted, 400);

            for (TextView one : new TextView[]{title, detail}) {
                one.setSingleLine();
                one.setEllipsize(TextUtils.TruncateAt.MIDDLE);
                texts.addView(one);
            }
            addView(texts, new LayoutParams(0, -2, 1));
            end = new FrameLayout(context);
            addView(end);
        }

        Row fill(int image, CharSequence name, CharSequence about) {
            setPadding(dp(getContext(), 16), getPaddingTop(), getPaddingRight(), getPaddingBottom());
            icon.setImageResource(image);
            icon.setImageTintList(ColorStateList.valueOf(Look.color(getContext(), R.attr.look_accent)));
            icon.setAlpha(1f);
            title.setText(name);
            detail.setText(about);
            detail.setTextColor(Look.color(getContext(), R.attr.look_muted));
            detail.setVisibility(about == null || about.length() == 0 ? GONE : VISIBLE);

            return this;
        }

        /** Of a site, in the place of the icon, when there is one. */
        void picture(Bitmap picture) {
            if (picture != null) {
                icon.setImageBitmap(picture);
                icon.setImageTintList(null);
            }
        }

        /** Belongs to the row above. */
        Row inside() {
            setPadding(dp(getContext(), 44), getPaddingTop(), getPaddingRight(), getPaddingBottom());

            return this;
        }

        Row end(View view) {
            end.removeAllViews();

            if (view != null) {
                end.addView(view);
            }

            return this;
        }

        Row tap(Runnable action) {
            setBackground(rounded(getContext(), 0, Look.radius(getContext())));
            setOnClickListener(view -> action.run());

            return this;
        }

        /** Three dots after all the rest, for what can be done with it. */
        Row menu(Runnable action) {
            ImageButton dots = button(getContext(), R.drawable.more, R.string.file_menu, view -> action.run());
            ((LayoutParams) dots.getLayoutParams()).leftMargin = -dp(getContext(), 10); // what is before keeps its distance by itself
            addView(dots);

            return this;
        }
    }

    /** One entry of a list as a card of its own: a round picture, two lines, a gauge, and a cross to take it away. */
    static final class Item extends FrameLayout {
        final LinearLayout card;
        final ImageView icon;
        final TextView title, detail;
        final FrameLayout gauge, end;

        Item(Context context) {
            super(context);
            setPadding(dp(context, 16), dp(context, 5), dp(context, 16), dp(context, 5));
            card = line(context);
            card.setMinimumHeight(dp(context, 74));
            card.setPadding(dp(context, 12), dp(context, 10), dp(context, 4), dp(context, 10));
            FrameLayout holder = new FrameLayout(context);
            holder.setBackground(filled(context, R.attr.look_raised, dp(context, 23)));
            icon = Ui.icon(context, R.drawable.file, R.attr.look_accent, 26);
            holder.addView(icon, new FrameLayout.LayoutParams(dp(context, 26), dp(context, 26), Gravity.CENTER));
            card.addView(holder, new LinearLayout.LayoutParams(dp(context, 46), dp(context, 46)));
            LinearLayout texts = column(context);
            texts.setPadding(dp(context, 14), 0, dp(context, 6), 0);
            title = text(context, "", 15.5f, R.attr.look_text, 600);
            title.setSingleLine();
            title.setEllipsize(TextUtils.TruncateAt.END);
            detail = text(context, "", 13.5f, R.attr.look_muted, 400);
            detail.setMaxLines(2);
            detail.setEllipsize(TextUtils.TruncateAt.END);
            gauge = new FrameLayout(context);
            texts.addView(title);
            texts.addView(detail);
            LinearLayout.LayoutParams under = new LinearLayout.LayoutParams(-1, dp(context, 6));
            under.topMargin = dp(context, 7);
            texts.addView(gauge, under);
            card.addView(texts, new LinearLayout.LayoutParams(0, -2, 1));
            end = new FrameLayout(context);
            card.addView(end);
            addView(card);
        }

        /** The current one is tinted. The picture of a site takes the place of the icon. */
        Item fill(int image, Bitmap picture, CharSequence name, CharSequence about, boolean current, Runnable open) {
            Context context = getContext();
            card.setBackground(rounded(context, Look.color(context, current ? R.attr.look_tint : R.attr.look_surface), Math.min(Look.radius(context), dp(context, 16))));

            if (picture == null) {
                icon.setImageResource(image);
                icon.setImageTintList(ColorStateList.valueOf(Look.color(context, R.attr.look_accent)));
            } else {
                icon.setImageBitmap(picture);
                icon.setImageTintList(null);
            }
            title.setText(name);
            detail.setText(about);
            detail.setContentDescription(null);
            detail.setTextColor(Look.color(context, R.attr.look_muted));
            gauge.removeAllViews();
            gauge.setVisibility(GONE);
            end.removeAllViews();
            card.setOnClickListener(view -> open.run());

            return this;
        }

        Item end(int image, int label, Runnable action) {
            end.addView(button(getContext(), image, label, view -> action.run()));

            return this;
        }

        Item gauge(double part) {
            gauge.addView(new Gauge(getContext(), part, false));
            gauge.setVisibility(VISIBLE);

            return this;
        }
    }

    /** Says that a row leads somewhere, as wide as a button so that all ends line up. */
    static View chevron(Context context) {
        FrameLayout holder = new FrameLayout(context);
        holder.addView(icon(context, R.drawable.next, R.attr.look_muted, 20), new FrameLayout.LayoutParams(dp(context, BUTTON_WIDTH), dp(context, 20)));

        return holder;
    }

    /** Between two rows of a card, from where their texts begin. */
    static View divider(Context context) {
        View line = new View(context);
        line.setBackgroundColor(Look.color(context, R.attr.look_line));
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, Math.max(1, dp(context, 0.6f)));
        params.leftMargin = dp(context, Look.current(context) == Look.TILES ? 78 : 62);
        params.rightMargin = dp(context, 18);
        line.setLayoutParams(params);

        return line;
    }

    /** A card in the look's surface colour. */
    static LinearLayout card(Context context) {
        LinearLayout card = column(context);
        card.setBackground(rounded(context, Look.color(context, R.attr.look_surface), Look.radius(context)));

        return card;
    }

    /** The top of a screen: the way back, what it shows, and its actions. */
    static final class Header extends LinearLayout {
        final ImageButton back;
        final TextView title, detail;
        final LinearLayout actions;

        Header(Activity activity, CharSequence name) {
            super(activity);
            setGravity(Gravity.CENTER_VERTICAL);
            setPadding(dp(activity, 6), dp(activity, 8), dp(activity, 6), dp(activity, 6));
            back = button(activity, R.drawable.back, R.string.go_back, view -> activity.onBackPressed());
            addView(back);
            LinearLayout texts = column(activity);
            texts.setPadding(dp(activity, 6), 0, dp(activity, 6), 0);
            title = Ui.title(activity, name, 20);
            title.setSingleLine();
            title.setEllipsize(TextUtils.TruncateAt.MIDDLE);
            detail = text(activity, "", 13.5f, R.attr.look_muted, 400);
            detail.setVisibility(GONE);
            texts.addView(title);
            texts.addView(detail);
            addView(texts, new LayoutParams(0, -2, 1));
            actions = line(activity);
            addView(actions);
        }

        Header action(int icon, int label, Runnable run) {
            actions.addView(button(getContext(), icon, label, view -> run.run()));

            return this;
        }

        void say(CharSequence about) {
            detail.setText(about);
            detail.setVisibility(about.length() == 0 ? GONE : VISIBLE);
        }
    }

    /** The way to the current folder: every part goes there. The first, an icon, is number 0. */
    static HorizontalScrollView crumbs(Context context, List<String> names, IntConsumer go) {
        LinearLayout line = line(context);
        line.setPadding(dp(context, 6), 0, dp(context, 12), 0);
        ImageButton top = button(context, R.drawable.pc, R.string.all_folders, view -> go.accept(0));
        top.setImageTintList(ColorStateList.valueOf(Look.color(context, names.isEmpty() ? R.attr.look_text : R.attr.look_accent)));
        top.setPadding(top.getPaddingLeft(), dp(context, 8), top.getPaddingRight(), dp(context, 8));
        line.addView(top, new LinearLayout.LayoutParams(dp(context, BUTTON_WIDTH), dp(context, 42)));

        for (int i = 1; i <= names.size(); i++) {
            int at = i;
            boolean here = i == names.size();
            line.addView(icon(context, R.drawable.next, R.attr.look_muted, 14));
            TextView part = text(context, names.get(i - 1), 14.5f, here ? R.attr.look_text : R.attr.look_accent, here ? 700 : 600);
            part.setSingleLine();
            part.setGravity(Gravity.CENTER_VERTICAL);
            part.setPadding(dp(context, 8), 0, dp(context, 8), 0);

            if (!here) {
                part.setBackground(rounded(context, 0, dp(context, 10)));
                part.setAccessibilityDelegate(asButton);
                part.setOnClickListener(view -> go.accept(at));
            }
            line.addView(part, new LinearLayout.LayoutParams(-2, dp(context, 42)));
        }
        HorizontalScrollView scroll = new HorizontalScrollView(context);
        scroll.setHorizontalScrollBarEnabled(false);
        scroll.setHorizontalFadingEdgeEnabled(true);
        scroll.setFadingEdgeLength(dp(context, 24));
        scroll.addView(line);
        scroll.addOnLayoutChangeListener((view, l, t, r, b, oldL, oldT, oldR, oldB) -> scroll.scrollTo(line.getWidth(), 0));

        return scroll;
    }

    static List<String> parts(Server.Folder folder) {
        List<String> parts = new ArrayList<>(List.of(RemoteFile.called(folder.root())));

        if (!folder.dir().isEmpty()) {
            parts.addAll(List.of(folder.dir().split("/")));
        }

        return parts;
    }

    /** The folder of part `i` of these crumbs, 1 being the place itself. */
    static Server.Folder part(Server.Folder folder, int i) {
        return new Server.Folder(folder.server(), folder.root(), String.join("/", parts(folder).subList(1, i)));
    }

    /** The bar at the bottom, or null for the look that has none. */
    static View addNavigation(Activity activity, LinearLayout root, Places here) {
        Look look = Look.current(activity);

        if (look == Look.CONTROL) {
            return null;
        }
        LinearLayout bar = line(activity);
        boolean floating = look == Look.RESUME;
        bar.setPadding(dp(activity, 6), dp(activity, 6), dp(activity, 6), dp(activity, 6));
        bar.setBackground(floating ? rounded(activity, Look.color(activity, R.attr.look_raised), dp(activity, 26))
                : rounded(activity, Look.color(activity, R.attr.look_surface), 0));

        for (Places one : List.of(Places.HOME, Places.INTERNET, Places.FILES, Places.MEDIA, Places.TRANSFERS)) {
            add(activity, bar, one, one == here);
        }
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);

        if (floating) {
            params.setMargins(dp(activity, 16), dp(activity, 6), dp(activity, 16), dp(activity, 12));
        }
        root.addView(bar, params);

        return bar;
    }

    private static void add(Activity activity, LinearLayout bar, Places place, boolean on) {
        boolean resume = Look.current(activity) == Look.RESUME;
        int color = on ? (resume ? R.attr.look_on_accent : R.attr.look_accent) : (resume ? R.attr.look_text : R.attr.look_muted);
        LinearLayout item = column(activity);
        item.setGravity(Gravity.CENTER);
        item.setMinimumHeight(dp(activity, 62));
        item.setBackground(rounded(activity, on && resume ? Look.color(activity, R.attr.look_accent) : 0, dp(activity, 20)));
        item.addView(icon(activity, place.icon, color, 26));
        TextView text = text(activity, activity.getString(place.label), 11.5f, color, on ? 700 : 600);
        text.setSingleLine();
        text.setGravity(Gravity.CENTER);
        item.addView(text);
        item.setSelected(on);
        item.setOnClickListener(view -> {
            if (!on) {
                place.go(activity);
            }
        });
        bar.addView(item, new LinearLayout.LayoutParams(0, -2, 1));
    }
}
