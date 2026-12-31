import 'dart:convert';
import 'package:redis/redis.dart';

class WorkflowSleepingException implements Exception {
  final String runId;
  final int wakeAtMs;
  WorkflowSleepingException(this.runId, this.wakeAtMs);
}

class GoNextStep {
  final Command cmd;
  final String runId;
  late final String stateKey;

  GoNextStep(this.cmd, this.runId) {
    stateKey = 'gonext:run:$runId';
  }

  Future<T> run<T>(String stepId, Future<T> Function() fn) async {
    final field = 'step:$stepId';
    final cached = await cmd.send_object(['HGET', stateKey, field]);

    if (cached != null) {
      final decoded = jsonDecode(cached as String);
      return decoded['output'] as T;
    }

    final output = await fn();
    final record = jsonEncode({
      'stepId': stepId,
      'status': 'COMPLETED',
      'output': output,
    });

    await cmd.send_object(['HSET', stateKey, field, record]);
    await cmd.send_object(['EXPIRE', stateKey, 7 * 24 * 3600]);
    return output;
  }

  Future<void> sleep(String stepId, int seconds) async {
    final field = 'sleep:$stepId';
    final nowMs = DateTime.now().millisecondsSinceEpoch;
    final status = await cmd.send_object(['HGET', stateKey, field]);

    if (status == 'DONE') return;
    if (status != null) {
      final wakeAt = int.parse(status as String);
      if (nowMs >= wakeAt) {
        await cmd.send_object(['HSET', stateKey, field, 'DONE']);
        return;
      }
      throw WorkflowSleepingException(runId, wakeAt);
    }

    final wakeAt = nowMs + (seconds * 1000);
    await cmd.send_object(['HSET', stateKey, field, wakeAt.toString()]);
    await cmd.send_object(['ZADD', 'gonext:timers', wakeAt, runId]);
    throw WorkflowSleepingException(runId, wakeAt);
  }
}
