package io.github.zinosaure.portolan;

import android.app.Activity;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.view.Gravity;
import android.widget.EditText;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.function.Consumer;

/** Runs an operation, and when it reaches a protected folder asks for a one-time code before trying again. */
final class CodeDialog {
    static <T> void call(Activity activity, Server server, String op, JSONObject arguments, Consumer<T> done, Consumer<String> failed) {
        CodeDialog.<T>attempt(activity, server, op, arguments, done, failure -> failed.accept(failure.message()));
    }

    static <T> void attempt(Activity activity, Server server, String op, JSONObject arguments, Consumer<T> done, Consumer<Server.Failure> failed) {
        server.<T>attempt(op, arguments, done, failure -> {
            if (!failure.locked() || activity.isFinishing()) {
                failed.accept(failure);
            } else {
                ask(activity, server, null, () -> CodeDialog.<T>attempt(activity, server, op, arguments, done, failed), () -> failed.accept(failure));
            }
        });
    }

    private static void ask(Activity activity, Server server, String complaint, Runnable open, Runnable cancelled) {
        EditText field = Ui.field(activity, "", "000000");
        field.setInputType(InputType.TYPE_CLASS_NUMBER);
        field.setGravity(Gravity.CENTER);
        field.setTextSize(26);
        field.setLetterSpacing(0.3f);
        Sheet sheet = new Sheet(activity).head(R.drawable.lock, activity.getString(R.string.protected_folder),
                complaint == null ? activity.getString(R.string.code_how) : complaint).add(field, 4).add(Ui.space(activity, 8), 0)
                .whenCancelled(cancelled).type(field);
        field.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence text, int start, int count, int after) {
            }

            @Override
            public void onTextChanged(CharSequence text, int start, int before, int count) {
            }

            @Override
            public void afterTextChanged(Editable text) {
                if (text.length() != 6) {
                    return;
                }
                sheet.dismiss();
                JSONObject code = new JSONObject();

                try {
                    code.put("code", text.toString());
                } catch (JSONException e) {
                    throw new IllegalStateException(e);
                }
                server.call("unlock", code, nothing -> open.run(), message -> {
                    if (!activity.isFinishing()) {
                        ask(activity, server, message, open, cancelled);
                    }
                });
            }
        });
        sheet.show();
    }
}
