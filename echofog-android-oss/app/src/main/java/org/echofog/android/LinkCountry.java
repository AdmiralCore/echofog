package org.echofog.android;

import android.content.Context;
import android.telephony.TelephonyManager;
import android.text.Editable;
import android.text.TextWatcher;
import android.widget.Button;
import android.widget.EditText;

/**
 * The country of the phone: what the telephony says, never the language of the system, which names
 * where the person is from and not where they are. On the linking screen the person must say one.
 */
final class LinkCountry {
    private LinkCountry() {
    }

    /** The country of the network, else of the SIM; "" when the phone has neither. */
    static String ofTelephony(Context context) {
        TelephonyManager phone = context.getSystemService(TelephonyManager.class);
        if (phone == null) {
            return "";
        }
        return LinkSteps.telephonyCountry(phone.getNetworkCountryIso(), phone.getSimCountryIso());
    }

    /** The button works only while the field holds a country. */
    static void require(EditText field, Button go) {
        field.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {
            }

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {
            }

            @Override
            public void afterTextChanged(Editable s) {
                go.setEnabled(!LinkSteps.countryCode(s.toString()).isEmpty());
            }
        });
        go.setEnabled(!LinkSteps.countryCode(field.getText().toString()).isEmpty());
    }
}
