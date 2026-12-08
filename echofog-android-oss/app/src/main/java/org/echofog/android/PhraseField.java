package org.echofog.android;

import android.content.Context;
import android.view.ActionMode;
import android.view.Menu;
import android.view.MenuItem;
import android.widget.EditText;

/**
 * The field a recovery phrase is typed or pasted into: what is in it cannot be taken out again. No
 * copy or cut (menu or keys), no share, no action of another app on the selection, and no drag of
 * selected text.
 */
final class PhraseField extends EditText {
    PhraseField(Context context) {
        super(context);
        // the menus offer only what puts text in or selects it; apps add their own actions to them
        ActionMode.Callback onlyIn = new ActionMode.Callback() {
            @Override
            public boolean onCreateActionMode(ActionMode mode, Menu menu) {
                strip(menu);
                return true;
            }

            @Override
            public boolean onPrepareActionMode(ActionMode mode, Menu menu) {
                strip(menu);
                return true;
            }

            @Override
            public boolean onActionItemClicked(ActionMode mode, MenuItem item) {
                return false;
            }

            @Override
            public void onDestroyActionMode(ActionMode mode) {}
        };
        setCustomSelectionActionModeCallback(onlyIn);
        setCustomInsertionActionModeCallback(onlyIn);
        // a long press on selected text starts a drag, which another window can take: swallow it
        setOnLongClickListener(v -> hasSelection());
    }

    private static boolean puts(int id) {
        return id == android.R.id.paste || id == android.R.id.pasteAsPlainText || id == android.R.id.selectAll;
    }

    private static void strip(Menu menu) {
        for (int i = menu.size() - 1; i >= 0; i--) {
            int id = menu.getItem(i).getItemId();
            if (!puts(id)) {
                menu.removeItem(id);
            }
        }
    }

    /** Every way the text menu and the keyboard shortcuts act on the text goes through here. */
    @Override
    public boolean onTextContextMenuItem(int id) {
        return !puts(id) || super.onTextContextMenuItem(id);
    }
}
