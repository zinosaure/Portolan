package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.DatePickerDialog;
import android.app.TimePickerDialog;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Toast;

import org.mozilla.geckoview.AllowOrDeny;
import org.mozilla.geckoview.GeckoResult;
import org.mozilla.geckoview.GeckoSession;

import java.time.LocalDate;
import java.time.LocalTime;
import java.time.format.DateTimeParseException;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.function.Consumer;
import java.util.function.Supplier;

/** The dialogs a page asks for. Gecko draws none itself: without this, not even a drop-down list opens. */
final class Prompts implements GeckoSession.PromptDelegate {
    private final Browser browser;

    Prompts(Browser browser) {
        this.browser = browser;
    }

    /** Shows a dialog whose buttons complete the result; closing it any other way dismisses the prompt. */
    private GeckoResult<PromptResponse> ask(BasePrompt prompt, String message, Fill fill) {
        if (browser.ui() == null) {
            return GeckoResult.fromValue(prompt.dismiss());
        }
        Activity activity = browser.ui().activity();
        GeckoResult<PromptResponse> result = new GeckoResult<>();
        AlertDialog.Builder dialog = new AlertDialog.Builder(activity).setTitle(prompt.title);

        if (message != null && !message.isEmpty()) {
            dialog.setMessage(message);
        }
        fill.fill(activity, dialog, answer -> result.complete(answer.get()));
        dialog.setOnDismissListener(d -> {
            if (!prompt.isComplete()) {
                result.complete(prompt.dismiss());
            }
        });
        dialog.show();

        return result;
    }

    private interface Fill {
        void fill(Activity activity, AlertDialog.Builder dialog, Consumer<Supplier<PromptResponse>> answer);
    }

    @Override
    public GeckoResult<PromptResponse> onAlertPrompt(GeckoSession session, AlertPrompt prompt) {
        return ask(prompt, prompt.message, (activity, dialog, answer) -> dialog.setPositiveButton(R.string.ok, null));
    }

    @Override
    public GeckoResult<PromptResponse> onButtonPrompt(GeckoSession session, ButtonPrompt prompt) {
        return ask(prompt, prompt.message, (activity, dialog, answer) -> dialog
                .setPositiveButton(R.string.ok, (d, w) -> answer.accept(() -> prompt.confirm(ButtonPrompt.Type.POSITIVE)))
                .setNegativeButton(R.string.cancel, (d, w) -> answer.accept(() -> prompt.confirm(ButtonPrompt.Type.NEGATIVE))));
    }

    @Override
    public GeckoResult<PromptResponse> onBeforeUnloadPrompt(GeckoSession session, BeforeUnloadPrompt prompt) {
        return ask(prompt, browser.context.getString(R.string.leave_page), (activity, dialog, answer) -> dialog
                .setPositiveButton(R.string.leave, (d, w) -> answer.accept(() -> prompt.confirm(AllowOrDeny.ALLOW)))
                .setNegativeButton(R.string.stay, (d, w) -> answer.accept(() -> prompt.confirm(AllowOrDeny.DENY))));
    }

    @Override
    public GeckoResult<PromptResponse> onRepostConfirmPrompt(GeckoSession session, RepostConfirmPrompt prompt) {
        return ask(prompt, browser.context.getString(R.string.send_again), (activity, dialog, answer) -> dialog
                .setPositiveButton(R.string.ok, (d, w) -> answer.accept(() -> prompt.confirm(AllowOrDeny.ALLOW)))
                .setNegativeButton(R.string.cancel, (d, w) -> answer.accept(() -> prompt.confirm(AllowOrDeny.DENY))));
    }

    /** Only called for windows opened without a tap. */
    @Override
    public GeckoResult<PromptResponse> onPopupPrompt(GeckoSession session, PopupPrompt prompt) {
        Toast.makeText(browser.context, R.string.popup_blocked, Toast.LENGTH_SHORT).show();

        return GeckoResult.fromValue(prompt.confirm(AllowOrDeny.DENY));
    }

    @Override
    public GeckoResult<PromptResponse> onTextPrompt(GeckoSession session, TextPrompt prompt) {
        return ask(prompt, prompt.message, (activity, dialog, answer) -> {
            EditText text = new EditText(activity);
            text.setText(prompt.defaultValue);
            dialog.setView(text).setNegativeButton(R.string.cancel, null)
                    .setPositiveButton(R.string.ok, (d, w) -> answer.accept(() -> prompt.confirm(text.getText().toString())));
        });
    }

    @Override
    public GeckoResult<PromptResponse> onAuthPrompt(GeckoSession session, AuthPrompt prompt) {
        boolean passwordOnly = (prompt.authOptions.flags & AuthPrompt.AuthOptions.Flags.ONLY_PASSWORD) != 0;

        return ask(prompt, prompt.message, (activity, dialog, answer) -> {
            EditText name = new EditText(activity), password = new EditText(activity);
            name.setHint(R.string.user_name);
            name.setText(prompt.authOptions.username);
            password.setHint(R.string.password);
            password.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
            LinearLayout fields = new LinearLayout(activity);
            fields.setOrientation(LinearLayout.VERTICAL);

            if (!passwordOnly) {
                fields.addView(name);
            }
            fields.addView(password);
            dialog.setView(fields).setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.ok, (d, w) ->
                    answer.accept(() -> passwordOnly ? prompt.confirm(password.getText().toString())
                            : prompt.confirm(name.getText().toString(), password.getText().toString())));
        });
    }

    @Override
    public GeckoResult<PromptResponse> onChoicePrompt(GeckoSession session, ChoicePrompt prompt) {
        List<ChoicePrompt.Choice> choices = new ArrayList<>();
        flatten(prompt.choices, choices);
        String[] labels = new String[choices.size()];
        boolean[] checked = new boolean[choices.size()];
        int selected = -1;

        for (int i = 0; i < labels.length; i++) {
            labels[i] = choices.get(i).label;
            checked[i] = choices.get(i).selected;

            if (checked[i]) {
                selected = i;
            }
        }
        int first = selected;

        return ask(prompt, null, (activity, dialog, answer) -> {
            if (prompt.type != ChoicePrompt.Type.MULTIPLE) {
                dialog.setSingleChoiceItems(labels, first, (d, i) -> {
                    answer.accept(() -> prompt.confirm(choices.get(i)));
                    d.dismiss();
                });

                return;
            }
            dialog.setMultiChoiceItems(labels, checked, (d, i, on) -> checked[i] = on)
                    .setNegativeButton(R.string.cancel, null)
                    .setPositiveButton(R.string.ok, (d, w) -> {
                        List<String> ids = new ArrayList<>();

                        for (int i = 0; i < checked.length; i++) {
                            if (checked[i]) {
                                ids.add(choices.get(i).id);
                            }
                        }
                        answer.accept(() -> prompt.confirm(ids.toArray(new String[0])));
                    });
        });
    }

    private static void flatten(ChoicePrompt.Choice[] from, List<ChoicePrompt.Choice> into) {
        for (ChoicePrompt.Choice choice : from) {
            if (choice.items != null) {
                flatten(choice.items, into);
            } else if (!choice.separator && !choice.disabled) {
                into.add(choice);
            }
        }
    }

    @Override
    public GeckoResult<PromptResponse> onDateTimePrompt(GeckoSession session, DateTimePrompt prompt) {
        if (browser.ui() == null) {
            return GeckoResult.fromValue(prompt.dismiss());
        }

        if (prompt.type == DateTimePrompt.Type.WEEK) {
            return ask(prompt, "2026-W01", (activity, dialog, answer) -> {
                EditText text = new EditText(activity);
                text.setText(prompt.defaultValue);
                dialog.setView(text).setNegativeButton(R.string.cancel, null)
                        .setPositiveButton(R.string.ok, (d, w) -> answer.accept(() -> prompt.confirm(text.getText().toString())));
            });
        }
        Activity activity = browser.ui().activity();
        GeckoResult<PromptResponse> result = new GeckoResult<>();
        String known = prompt.defaultValue == null ? "" : prompt.defaultValue;

        if (prompt.type == DateTimePrompt.Type.TIME) {
            pickTime(activity, prompt, result, known, "");

            return result;
        }
        LocalDate day = LocalDate.now();

        try {
            if (known.length() == 7) {
                day = LocalDate.parse(known + "-01");
            } else if (known.length() >= 10) {
                day = LocalDate.parse(known.substring(0, 10));
            }
        } catch (DateTimeParseException e) {
            // today, then
        }
        DatePickerDialog dates = new DatePickerDialog(activity, (view, year, month, date) -> {
            String picked = String.format(Locale.ROOT, "%04d-%02d-%02d", year, month + 1, date);

            if (prompt.type == DateTimePrompt.Type.DATETIME_LOCAL) {
                pickTime(activity, prompt, result, known.length() >= 16 ? known.substring(11, 16) : "", picked + "T");
            } else {
                result.complete(prompt.confirm(prompt.type == DateTimePrompt.Type.MONTH ? picked.substring(0, 7) : picked));
            }
        }, day.getYear(), day.getMonthValue() - 1, day.getDayOfMonth());
        dates.setOnCancelListener(d -> result.complete(prompt.dismiss()));
        dates.show();

        return result;
    }

    private static void pickTime(Activity activity, DateTimePrompt prompt, GeckoResult<PromptResponse> result, String known, String before) {
        LocalTime time = LocalTime.now();

        try {
            if (!known.isEmpty()) {
                time = LocalTime.parse(known);
            }
        } catch (DateTimeParseException e) {
            // now, then
        }
        TimePickerDialog times = new TimePickerDialog(activity, (view, hour, minute) ->
                result.complete(prompt.confirm(before + String.format(Locale.ROOT, "%02d:%02d", hour, minute))),
                time.getHour(), time.getMinute(), true);
        times.setOnCancelListener(d -> result.complete(prompt.dismiss()));
        times.show();
    }

    @Override
    public GeckoResult<PromptResponse> onFilePrompt(GeckoSession session, FilePrompt prompt) {
        if (browser.ui() == null) {
            return GeckoResult.fromValue(prompt.dismiss());
        }
        GeckoResult<PromptResponse> result = new GeckoResult<>();
        Handler ui = new Handler(Looper.getMainLooper());
        browser.ui().activity().pickFiles(prompt.mimeTypes, prompt.type == FilePrompt.Type.MULTIPLE, chosen ->
                browser.inBackground(() -> {
                    Uri[] files = Uploads.copy(browser.context, chosen);
                    ui.post(() -> result.complete(files.length == 0 ? prompt.dismiss()
                            : prompt.type == FilePrompt.Type.MULTIPLE ? prompt.confirm(browser.context, files)
                            : prompt.confirm(browser.context, files[0])));
                }));

        return result;
    }
}
