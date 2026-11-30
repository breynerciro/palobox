package org.dpdns.palobox.twa;

import android.accessibilityservice.AccessibilityService;
import android.view.KeyEvent;
import android.view.accessibility.AccessibilityEvent;

/**
 * Televisor: canal arriba pasa a la siguiente canción y canal abajo a la anterior. Dentro de la app lo hace
 * LauncherActivity; fuera (en el inicio, en otra app) Android no le da esas teclas a nadie más que a la app que está a la
 * vista, y la única forma de verlas es este servicio de accesibilidad, que se activa una vez en Ajustes. Solo las toma
 * mientras PaloBox suena en este televisor: si no, siguen cambiando de canal como siempre.
 */
public final class ChannelKeys extends AccessibilityService {
    /** ¿Es canal arriba o abajo? Entonces la consume y, en la primera pulsación, cambia de canción. */
    static boolean handle(KeyEvent e) {
        int k = e.getKeyCode();
        if (k != KeyEvent.KEYCODE_CHANNEL_UP && k != KeyEvent.KEYCODE_CHANNEL_DOWN) return false;
        // Solo la primera pulsación: dejar el botón oprimido no se salta media cola.
        if (e.getAction() == KeyEvent.ACTION_DOWN && e.getRepeatCount() == 0) Web.command(k == KeyEvent.KEYCODE_CHANNEL_UP ? "next" : "prev", 0);
        return true;
    }

    @Override
    protected boolean onKeyEvent(KeyEvent e) {
        return Player.get(this).sounding && handle(e);
    }

    @Override public void onAccessibilityEvent(AccessibilityEvent e) {}
    @Override public void onInterrupt() {}
}
