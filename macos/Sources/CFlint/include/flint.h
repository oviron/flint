// The functions of the Go engine library; see bridge/bridge.go.
#ifndef FLINT_H
#define FLINT_H

// Receives an event of the model as JSON; the text lives until it returns.
typedef void (*FlintEmit)(const char *event);

// Starts the model in the given language; emit hears every event, off the
// main thread.
void FlintStart(char *lang, FlintEmit emit);
// Hands the model one message as JSON; it does not wait.
void FlintSend(char *message);
// Turns off what runs, as the app quits; returns once the system is as it was.
void FlintStop(void);

#endif
