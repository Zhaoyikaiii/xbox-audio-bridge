#pragma once

enum { XPConnect = 1, XPVolumeUp, XPVolumeDown, XPMute, XPMicrophone, XPSignIn };
void xpRun(void);
void xpStop(void);
void xpRefresh(const char *status, int volume, int muted, int mic, int canConnect, int canSignIn);
void xpMessage(const char *text);
void xpAction(int action);
void xpUpdate(void);
