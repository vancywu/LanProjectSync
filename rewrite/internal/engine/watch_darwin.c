#if defined(__APPLE__)
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdint.h>

extern void goFSEventsCallback(uintptr_t token, uint32_t flags);

static void lps_fsevents_cb(
	ConstFSEventStreamRef streamRef,
	void *clientCallBackInfo,
	size_t numEvents,
	void *eventPaths,
	const FSEventStreamEventFlags eventFlags[],
	const FSEventStreamEventId eventIds[]
) {
	(void)streamRef;
	(void)eventPaths;
	(void)eventIds;
	uint32_t combined = 0;
	for (size_t i = 0; i < numEvents; i++) {
		combined |= (uint32_t)eventFlags[i];
	}
	goFSEventsCallback((uintptr_t)clientCallBackInfo, combined);
}

int lps_fsevents_start(
	const char *path,
	uintptr_t token,
	FSEventStreamRef *out_stream,
	dispatch_queue_t *out_queue
) {
	CFStringRef cfPath = CFStringCreateWithCString(kCFAllocatorDefault, path, kCFStringEncodingUTF8);
	if (!cfPath) {
		return 0;
	}
	const void *values[1] = { cfPath };
	CFArrayRef paths = CFArrayCreate(kCFAllocatorDefault, values, 1, &kCFTypeArrayCallBacks);
	CFRelease(cfPath);
	if (!paths) {
		return 0;
	}
	FSEventStreamContext ctx = { 0, (void *)token, NULL, NULL, NULL };
	FSEventStreamCreateFlags flags =
		kFSEventStreamCreateFlagNoDefer |
		kFSEventStreamCreateFlagFileEvents |
		kFSEventStreamCreateFlagWatchRoot;
	FSEventStreamRef stream = FSEventStreamCreate(
		kCFAllocatorDefault,
		lps_fsevents_cb,
		&ctx,
		paths,
		kFSEventStreamEventIdSinceNow,
		0.1,
		flags
	);
	CFRelease(paths);
	if (!stream) {
		return 0;
	}
	dispatch_queue_t queue = dispatch_queue_create("com.generalstore.fsevents", DISPATCH_QUEUE_SERIAL);
	if (!queue) {
		FSEventStreamRelease(stream);
		return 0;
	}
	FSEventStreamSetDispatchQueue(stream, queue);
	if (!FSEventStreamStart(stream)) {
		FSEventStreamInvalidate(stream);
		FSEventStreamRelease(stream);
		dispatch_release(queue);
		return 0;
	}
	*out_stream = stream;
	*out_queue = queue;
	return 1;
}

void lps_fsevents_stop(FSEventStreamRef stream, dispatch_queue_t queue) {
	if (stream) {
		FSEventStreamStop(stream);
		FSEventStreamInvalidate(stream);
		FSEventStreamRelease(stream);
	}
	if (queue) {
		dispatch_release(queue);
	}
}
#endif
