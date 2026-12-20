"""Pure functional-budget contract. Never starts Docker or a workload."""
import ast
import importlib.util
import io
import json
import os
import hashlib
from pathlib import Path
import shutil
import select
import subprocess
import tempfile
import threading
import sys
import time
from contextlib import contextmanager
import unittest
from contextlib import redirect_stdout
from unittest.mock import Mock, patch

spec=importlib.util.spec_from_file_location('http_budget',Path(__file__).with_name('metrics-http-budget.py'))
m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)

CLEANUP_DOWN = '--profile python-http --profile block-capacity --profile cdc-native down --volumes --remove-orphans'


def row(cpu=1,memory=512*1024**2):
    return {'HostConfig':{'NanoCpus':int(cpu*1e9),'Memory':memory,'Tmpfs':{'/tmp':'size=16m,mode=1777'}},'State':{'Status':'running','OOMKilled':False},'SizeRw':100}


def compile_history():
    return {stage:{'started_monotonic_ns':100+i*100,'finished_monotonic_ns':150+i*100,'exit_code':0}
            for i,stage in enumerate(m.COMPILE_STAGES)}


def waiting_group():
    proof={'pid':700001,'pgid':700001,'sid':700001,'uid':os.geteuid(),'stage':'process_source'}
    leader={**proof,'ppid':700000,'birth':'17','state':'D'}
    child={**leader,'pid':700002,'ppid':leader['pid'],'birth':'18','state':'T'}
    return proof,[leader,child,{**child,'pid':700003,'birth':'19'}]


class CompileWaitEvidence(unittest.TestCase):
    def test_one_observation_after_threshold_only_for_a_waiting_group(self):
        for duration,state,expected in ((.099,'D',0),(.1,'T',0),(.1,'D',1)):
            with self.subTest(duration=duration,state=state):
                proof,rows=waiting_group();rows[0]['state']=state;now=[0.0];facts={};sent=[]
                def inventory(*args):
                    if m.signal.SIGCONT in sent:
                        return [{**r,'state':'S'} for r in rows]
                    return rows
                def send(proof,sig,end):sent.append(sig)
                def delay(value):now[0]+=value
                with patch.object(m,'checked_group',side_effect=inventory),patch.object(m,'group_signal',side_effect=send),patch.object(m,'compile_wait_observation',return_value={'status':'complete'}) as observe,patch.object(m.time,'monotonic',side_effect=lambda:now[0]),patch.object(m.time,'monotonic_ns',side_effect=lambda:round(now[0]*1e9)),patch.object(m.time,'sleep',side_effect=delay):
                    if state=='D':
                        with self.assertRaises(m.BudgetFailure):
                            with m.paused_compile(proof,duration+.000001,facts):self.fail('D admitted')
                    else:
                        with m.paused_compile(proof,4,facts):pass
                self.assertEqual(observe.call_count,expected)
                self.assertEqual(sent,[m.signal.SIGSTOP,m.signal.SIGCONT]);self.assertTrue(facts['resumed'])

    def test_replays_465_attempts_and_keeps_first_failure_with_one_probe(self):
        proof,rows=waiting_group();facts={};now=[0.0];calls=[0];sent=[]
        failure=m.BudgetFailure('http_compile_coordination_deadline','compile_inventory','deadline')
        def inventory(*args):
            if m.signal.SIGCONT in sent:return [{**r,'state':'S'}for r in rows]
            calls[0]+=1
            if calls[0]==466:now[0]=4;raise failure
            now[0]=min(3.999,(calls[0]-1)*4/465)
            return rows
        with patch.object(m,'checked_group',side_effect=inventory),patch.object(m,'group_signal',side_effect=lambda p,s,e:sent.append(s)),patch.object(m,'compile_wait_observation',return_value={'status':'complete'}) as observe,patch.object(m.time,'monotonic',side_effect=lambda:now[0]),patch.object(m.time,'monotonic_ns',side_effect=lambda:round(now[0]*1e9)),patch.object(m.time,'sleep'):
            with self.assertRaises(m.BudgetFailure) as caught:
                with m.paused_compile(proof,4,facts):self.fail('D admitted')
        self.assertIs(caught.exception,failure);observe.assert_called_once()
        c=facts['confirmation'];self.assertEqual((c['attempts'],c['completed'],c['membership_changes']),(465,464,0))
        self.assertEqual(c['last_completed']['state_counts']['D'],1);self.assertEqual(c['last_completed']['state_counts']['T'],2)
        self.assertTrue(facts['resumed']);self.assertNotIn('confirmed',facts)

    def test_roles_relations_and_only_d_members_are_read(self):
        proof,rows=waiting_group()
        with patch.object(m,'owned_wait_channel',return_value='process_start_wait_candidate') as read:
            value=m.compile_wait_observation(proof,rows,m.time.monotonic()+4)
        read.assert_called_once_with(proof,rows[0],read.call_args.args[2])
        self.assertEqual(value['role_state_counts']['leader']['D'],1)
        self.assertEqual(value['role_state_counts']['other_member']['T'],2)
        self.assertEqual(value['d_stopped_child_edges'],2)
        self.assertEqual(value['wait_counts']['process_start_wait_candidate'],1)
        self.assertEqual(value['unattempted_d_members'],0)
        encoded=json.dumps(value)
        for raw in ('700001','700002','pid','birth','/proc','kernel_clone'):self.assertNotIn(raw,encoded)
        self.assertLessEqual(value['started_monotonic_ns'],value['finished_monotonic_ns'])

    def test_expired_budget_and_member_limit_never_start_reads(self):
        proof,rows=waiting_group()
        for count,end in ((3,0),(65,m.time.monotonic()+4)):
            with self.subTest(count=count),patch.object(m,'owned_wait_channel') as read:
                value=m.compile_wait_observation(proof,(rows*22)[:count],end)
            read.assert_not_called();self.assertIn(value['status'],('deadline','over_budget'))

    def test_exact_member_limit_has_one_read_per_d_without_an_extra_inventory(self):
        proof,rows=waiting_group()
        members=[{**rows[0],'pid':700001+i} for i in range(64)]
        with patch.object(m,'owned_wait_channel',return_value='other') as read,patch.object(m,'checked_group') as inventory:
            value=m.compile_wait_observation(proof,members,m.time.monotonic()+4)
        self.assertEqual(read.call_count,64);inventory.assert_not_called()
        self.assertEqual(value['wait_counts']['other'],64);self.assertEqual(value['status'],'complete')

    def test_unowned_or_non_d_member_is_never_opened(self):
        proof,rows=waiting_group()
        for change in ({'uid':os.geteuid()+1},{'sid':9},{'pgid':9},{'state':'T'},{'birth':''}):
            with self.subTest(change=change),patch.object(m.sys,'platform','linux'),patch.object(m.os,'open') as opened:
                value=m.owned_wait_channel(proof,{**rows[0],**change},m.time.monotonic()+4)
            opened.assert_not_called();self.assertIn(value,('identity_changed','state_changed'))

    def test_probe_deadline_retains_guard_failure_and_resume_failure_cannot_replace_it(self):
        proof,rows=waiting_group();now=[0.0];facts={};sent=[]
        def inventory(*args):
            if m.signal.SIGCONT in sent:raise m.BudgetFailure('restore_failure','compile_resume','deadline')
            m.bounded(4,'compile_inventory');return rows
        def consume(*args):now[0]=4;return {'status':'deadline'}
        with patch.object(m.time,'monotonic',side_effect=lambda:now[0]),patch.object(m.time,'monotonic_ns',side_effect=lambda:round(now[0]*1e9)),patch.object(m.time,'sleep',side_effect=lambda _:now.__setitem__(0,now[0]+.1)),patch.object(m,'checked_group',side_effect=inventory),patch.object(m,'group_signal',side_effect=lambda p,s,e:sent.append(s)),patch.object(m,'compile_wait_observation',side_effect=consume) as observe:
            with self.assertRaises(m.BudgetFailure) as caught:
                with m.paused_compile(proof,4,facts):self.fail('deadline admitted')
        self.assertEqual(caught.exception.detail['stage'],'compile_pause')
        self.assertEqual(facts['resume_error'],'resume_failed');observe.assert_called_once()
        self.assertEqual(sent,[m.signal.SIGSTOP,m.signal.SIGCONT]);self.assertNotIn('confirmed',facts)

    def test_diagnostic_consuming_deadline_does_not_start_another_read_or_admit_d(self):
        proof,rows=waiting_group();now=[.2];calls=[]
        def consume(*args):calls.append(1);now[0]=4;return 'deadline'
        with patch.object(m.time,'monotonic',side_effect=lambda:now[0]),patch.object(m.time,'monotonic_ns',side_effect=lambda:round(now[0]*1e9)),patch.object(m,'owned_wait_channel',side_effect=consume):
            value=m.compile_wait_observation(proof,[*rows,{**rows[0],'pid':700004}],4)
        self.assertEqual(len(calls),1);self.assertEqual(value['status'],'deadline')
        self.assertEqual(value['unattempted_d_members'],1)

    def read_channel(self,channel,*,change=None,read_error=None,platform='linux',changed_uid=False):
        proof,rows=waiting_group();row=rows[0];opened=[];closed=[];reads=[];stat_calls=[0]
        def raw_stat(changes=None):
            r={**row,**(changes or {})};fields=['0']*20
            for i,k in ((0,'state'),(1,'ppid'),(2,'pgid'),(3,'sid'),(19,'birth')):fields[i]=str(r[k])
            return (str(r['pid'])+' (private command) '+' '.join(fields)).encode()
        def open_file(path,flags,**kw):
            opened.append((path,flags,kw))
            if path=='stat':return 20
            if path=='wchan':
                if read_error:raise read_error
                return 30
            return 10
        def read(fd,size):
            reads.append((fd,size))
            if fd==30:return channel
            stat_calls[0]+=1;return raw_stat(change if stat_calls[0]>1 else None)
        uid_calls=[0]
        def uid(fd):
            uid_calls[0]+=1
            return type('Stat',(),{'st_uid':row['uid']+int(changed_uid and uid_calls[0]>1)})()
        with patch.object(m.sys,'platform',platform),patch.object(m.os,'open',side_effect=open_file),patch.object(m.os,'read',side_effect=read),patch.object(m.os,'close',side_effect=lambda fd:closed.append(fd)),patch.object(m.os,'fstat',side_effect=uid):
            result=m.owned_wait_channel(proof,row,m.time.monotonic()+4)
        if platform=='linux':
            self.assertEqual(sorted(closed),sorted([10]+[20 for _ in range(stat_calls[0])]+([30]if any(fd==30 for fd,_ in reads)else [])))
        else:self.assertEqual(opened,[])
        for path,flags,kw in opened:
            self.assertTrue(flags&m.os.O_NOFOLLOW)
            if path in ('stat','wchan'):self.assertEqual(kw['dir_fd'],10)
        self.assertLessEqual(sum(fd==30 for fd,_ in reads),1)
        self.assertTrue(all(size==128 for fd,size in reads if fd==30))
        return result

    def test_channel_categories_are_closed_and_raw_values_never_leave_adapter(self):
        for raw,category in ((b'kernel_clone','process_start_wait_candidate'),(b'wait_for_vfork_done','process_start_wait_candidate'),(b'io_schedule','io_wait_candidate'),(b'wait_for_completion','completion_wait'),(b'private_unknown_symbol','other'),(b'0','zero'),(b'','empty'),(b'a'*128,'over_budget'),(b'bad\x00symbol','invalid')):
            with self.subTest(category=category):self.assertEqual(self.read_channel(raw),category)

    def test_identity_state_and_permissions_do_not_retry_or_classify_old_symbol(self):
        for change in ({'birth':'99'},{'sid':700004},{'pgid':700004},{'state':'T'}):
            with self.subTest(change=change):self.assertIn(self.read_channel(b'kernel_clone',change=change),('identity_changed','state_changed'))
        self.assertEqual(self.read_channel(b'',read_error=PermissionError()),'permission_denied')
        self.assertEqual(self.read_channel(b'',read_error=FileNotFoundError()),'vanished')
        self.assertEqual(self.read_channel(b'',read_error=OSError()),'read_error')
        self.assertEqual(self.read_channel(b'kernel_clone',platform='darwin'),'not_supported')
        self.assertEqual(self.read_channel(b'kernel_clone',changed_uid=True),'identity_changed')

    def test_symlink_cannot_replace_wait_channel_in_pinned_directory(self):
        proof,rows=waiting_group();fields=['0']*20
        for i,k in ((0,'state'),(1,'ppid'),(2,'pgid'),(3,'sid'),(19,'birth')):fields[i]=str(rows[0][k])
        real_open=os.open
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);(root/'stat').write_text('700001 (private command) '+' '.join(fields))
            (root/'secret').write_text('kernel_clone');(root/'wchan').symlink_to(root/'secret')
            def open_file(path,flags,**kw):
                return real_open(str(root) if path=='/proc/700001' else path,flags,**kw)
            with patch.object(m.sys,'platform','linux'),patch.object(m.os,'open',side_effect=open_file):
                self.assertEqual(m.owned_wait_channel(proof,rows[0],m.time.monotonic()+4),'read_error')


def prepare_function(work,name='prepare_http_test_binaries'):
    path=Path(m.__file__).with_name('monitor-metrics-probe.py')
    node=next(n for n in ast.parse(path.read_text()).body if isinstance(n,ast.FunctionDef) and n.name==name)
    namespace={'os':os,'Path':Path,'subprocess':subprocess,'__file__':str(path),'WORK':work,'print':Mock()}
    exec(compile(ast.Module(body=[node],type_ignores=[]),str(path),'exec'),namespace)
    return namespace[name]


class HTTPBudget(unittest.TestCase):
    def test_pause_waits_for_stable_members_and_always_resumes(self):
        proof={'stage':'gateway_control'};facts={};rows=[{'pid':7,'birth':'1','state':'T'}]
        def signal_group(proof,sig,end):
            if sig==m.signal.SIGCONT:rows[0]['state']='S'
        with patch.object(m,'checked_group',return_value=rows),patch.object(m,'group_signal',side_effect=signal_group) as send,patch.object(m.time,'sleep'):
            with m.paused_compile(proof,m.time.monotonic()+4,facts):
                self.assertEqual([c.args[1] for c in send.call_args_list],[m.signal.SIGSTOP]);self.assertTrue(facts['confirmed'])
        self.assertEqual([c.args[1] for c in send.call_args_list],[m.signal.SIGSTOP,m.signal.SIGCONT])
        self.assertTrue(facts['resumed'])

    def test_pause_confirmation_failure_resumes_before_propagating(self):
        failure=m.BudgetFailure('pause_timeout','compile_pause','deadline');facts={}
        with patch.object(m,'checked_group',side_effect=[[{'state':'R'}],failure,[{'state':'R'}]]),patch.object(m,'group_signal') as send:
            with self.assertRaises(m.BudgetFailure) as caught:
                with m.paused_compile({'stage':'gateway_control'},m.time.monotonic()+4,facts):self.fail('unconfirmed group was read')
        self.assertIs(caught.exception,failure);self.assertTrue(facts['resumed'])
        self.assertEqual([c.args[1] for c in send.call_args_list],[m.signal.SIGSTOP,m.signal.SIGCONT])

    def test_confirmation_diagnostics_distinguish_waiting_members_from_a_slow_inventory(self):
        for slow_inventory in (False,True):
            with self.subTest(slow_inventory=slow_inventory):
                now=[1.0];facts={};sent=[];calls=[]
                rows=[{'pid':7,'birth':'1','state':'D'},{'pid':8,'birth':'2','state':'T'}]
                def inventory(proof,end):
                    calls.append(now[0])
                    if len(calls)>1 and m.signal.SIGCONT not in sent:
                        now[0]+=4 if slow_inventory else .2
                    m.bounded(end,'compile_inventory')
                    return rows
                def send(proof,sig,end):
                    sent.append(sig)
                    if sig==m.signal.SIGCONT:
                        for row in rows:row['state']='S'
                with patch.object(m.time,'monotonic',side_effect=lambda:now[0]),patch.object(m.time,'monotonic_ns',side_effect=lambda:int(now[0]*1e9)),patch.object(m.time,'sleep',side_effect=lambda delay:now.__setitem__(0,now[0]+delay)),patch.object(m,'checked_group',side_effect=inventory),patch.object(m,'group_signal',side_effect=send):
                    with self.assertRaises(m.BudgetFailure) as caught:
                        with m.paused_compile({'stage':'gateway_control'},5,facts):self.fail('non-stopped group was read')
                self.assertEqual(caught.exception.detail['stage'],'compile_inventory')
                self.assertEqual(sent,[m.signal.SIGSTOP,m.signal.SIGCONT]);self.assertTrue(facts['resumed'])
                self.assertNotIn('confirmed',facts)
                self.assertIn('confirmation',facts)
                proof=facts['confirmation'];self.assertEqual(proof['attempts'],proof['completed']+1)
                self.assertEqual(len(calls),proof['attempts']+2)  # Initial ownership and mandatory restoration only.
                self.assertEqual(proof['membership_changes'],0)
                if slow_inventory:self.assertIsNone(proof['last_completed'])
                else:
                    self.assertGreater(proof['completed'],1)
                    self.assertEqual(proof['last_completed']['state_counts'],{'R':0,'S':0,'D':1,'T':1,'t':0,'Z':0,'X':0,'I':0,'other':0})
                    self.assertLess(proof['last_completed']['finished_monotonic_ns'],proof['last_attempt_started_monotonic_ns'])
                self.assertNotIn('pid',json.dumps(proof));self.assertNotIn('birth',json.dumps(proof))

    def test_confirmation_diagnostics_keep_only_last_complete_closed_snapshot(self):
        facts={};calls=[0]
        rows=[{'pid':7,'birth':'1','state':'T'}]
        def inventory(proof,end):
            calls[0]+=1
            if calls[0]==2:return rows+[{'pid':8,'birth':'2','state':'private-state'}]
            if calls[0]>=3:rows[0]['birth']='3'
            return rows
        with patch.object(m,'checked_group',side_effect=inventory),patch.object(m,'group_signal'),patch.object(m.time,'sleep'):
            # The restoration observation is running, without another inventory for diagnostics.
            with m.paused_compile({'stage':'gateway_control'},m.time.monotonic()+4,facts):rows[0]['state']='S'
        self.assertIn('confirmation',facts)
        proof=facts['confirmation'];self.assertEqual(proof['attempts'],3);self.assertEqual(proof['completed'],3)
        self.assertEqual(proof['membership_changes'],1)
        self.assertEqual(proof['last_completed']['state_counts'],{'R':0,'S':0,'D':0,'T':1,'t':0,'Z':0,'X':0,'I':0,'other':0})
        self.assertEqual(calls[0],5);self.assertNotIn('private-state',json.dumps(facts));self.assertTrue(facts['resumed'])

    def test_foreign_self_reused_or_escaped_group_never_receives_a_signal(self):
        proof={'stage':'gateway_control','pid':999991,'pgid':999991,'sid':999991,'birth':'100','uid':os.geteuid(),
               'caller_pid':999992,'caller_birth':'10','caller_group':999992,'state':'active'}
        owner={'pid':999991,'pgid':999991,'sid':999991,'birth':'100','uid':os.geteuid(),'ppid':999992,'state':'S'}
        caller={'pid':999992,'pgid':999992,'birth':'10','uid':os.geteuid(),'state':'S'}
        for change in ({'pid':os.getpid()},{'birth':'reused'},{'uid':os.geteuid()+1},{'stage':'unknown'}):
            with self.subTest(change=change),patch.object(m,'process_identity',side_effect=[owner,caller]),patch.object(m.os,'killpg') as send:
                with self.assertRaises(m.BudgetFailure):m.group_signal({**proof,**change},m.signal.SIGSTOP,m.time.monotonic()+4)
                send.assert_not_called()
        escaped={**owner,'pid':999993,'pgid':999993}
        with patch.object(m,'process_identity',side_effect=[owner,caller]),patch.object(m,'process_rows',return_value=[owner,escaped]):
            with self.assertRaisesRegex(m.BudgetFailure,'owner_invalid'):m.checked_group(proof,m.time.monotonic()+4)
        with patch.object(m,'process_identity',side_effect=[{**owner,'state':'Z','sid':None,'uid':999},caller]),patch.object(m,'process_rows',return_value=[{**owner,'state':'Z','sid':None,'uid':999}]):
            self.assertEqual(m.checked_group(proof,m.time.monotonic()+4)[0]['state'],'Z')

    def test_full_deadline_includes_pause_read_and_restore(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';owner={'case':'http-quality','project':'owned','work':directory,'compile_group':{'stage':'gateway_control'}}
            receipt.write_text(json.dumps(owner))
            with patch.object(m.time,'monotonic',return_value=0) as clock:
                @contextmanager
                def pause(*args):
                    clock.return_value=1;yield;clock.return_value=4.1
                with patch.object(m,'paused_compile',side_effect=pause),patch.object(m,'sample',return_value={}) as read:
                    with self.assertRaisesRegex(m.BudgetFailure,'sample_deadline'):m.owned_sample(owner,receipt)
                self.assertEqual(read.call_args.args[1],4);self.assertEqual(read.call_args.kwargs,{'reserve_seconds':.05})

    def test_root_missing_is_failed_instead_of_zero_and_reserve_is_not_added(self):
        with tempfile.TemporaryDirectory() as directory:
            work=Path(directory)/'addp-metrics-t2.missing';owner={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':str(work)}
            failure=subprocess.CalledProcessError(1,['du'],stderr=b'du: '+str(work).encode()+b': No such file or directory\n')
            with patch.object(m.time,'monotonic',return_value=0),patch.object(m.subprocess,'check_output',side_effect=[b'',failure]) as execute:
                with self.assertRaises(m.BudgetFailure) as caught:m.sample(owner,4,reserve_seconds=.05)
            self.assertEqual(caught.exception.detail['root_observation'],'missing')
            self.assertEqual(execute.call_count,2);self.assertTrue(all(c.kwargs['timeout']==3.95 for c in execute.call_args_list))

    def test_cleanup_terminates_group_before_returning_handoff_and_keeps_deadline(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';proof={'stage':'gateway_control'};receipt.write_text(json.dumps({'compile_group':proof,'cleanup_deadline_monotonic':m.time.monotonic()+20}))
            with open(str(receipt)+'.lock','a') as lock,patch.object(m,'cleanup_compile') as destroy:
                value=m.begin_cleanup(receipt,lock.fileno())
            destroy.assert_called_once();self.assertEqual(destroy.call_args.args[2],value['cleanup_deadline_monotonic'])
            self.assertTrue(value['cleanup_started'])

    def test_unregistered_bootstrap_is_killed_and_reaped_on_identity_read_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';receipt.write_text(json.dumps({'case':'http-quality'}));children=[];original=m.subprocess.Popen
            failure=m.BudgetFailure('identity_read_failed','compile_owner','invalid')
            def launch(*args,**kwargs):
                child=original(*args,**kwargs);children.append(child);return child
            with patch.object(m.subprocess,'Popen',side_effect=launch),patch.object(m,'process_identity',side_effect=failure):
                with self.assertRaises(m.BudgetFailure) as caught:
                    m.run_owned_compile(receipt,'gateway_control',['go','test','-c','./processmetrics'],directory,dict(os.environ),timeout=5)
            self.assertIs(caught.exception,failure);self.assertEqual(len(children),1)
            self.assertEqual(children[0].returncode,-m.signal.SIGKILL)
            self.assertNotIn('compile_group',json.loads(receipt.read_text()))

    def test_secondary_cleanup_error_keeps_the_first_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';receipt.write_text(json.dumps({'case':'http-quality'}))
            first=m.BudgetFailure('first_identity_failure','compile_owner','invalid')
            child=Mock(pid=999991);child.wait.side_effect=RuntimeError('reap_failed')
            with patch.object(m.subprocess,'Popen',return_value=child),patch.object(m,'process_identity',side_effect=first),patch.object(m.os,'killpg'),patch.object(m,'bounded',side_effect=RuntimeError('ack_failed')):
                with self.assertRaises(m.BudgetFailure) as caught:m.run_owned_compile(receipt,'gateway_control',['go','test','-c','./processmetrics'],directory,dict(os.environ))
            self.assertIs(caught.exception,first)
            self.assertEqual(json.loads(receipt.read_text())['compile_cleanup_error'],'group_reap_unproven')

    def test_compile_publication_and_early_cleanup_cannot_overwrite_each_other(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            entered=threading.Event();release=threading.Event();cleaning=threading.Event();errors=[]
            def timestamp():
                entered.set()
                if not release.wait(3):raise RuntimeError('fixture_release_missing')
                return 100
            def writer():
                try:m.record_compile_boundary(receipt,'gateway_control','start')
                except BaseException as error:errors.append(error)
            def cleanup():
                try:
                    cleaning.set()
                    with open(str(receipt)+'.lock','a') as lock:m.begin_cleanup(receipt,lock.fileno())
                except BaseException as error:errors.append(error)
            with patch.object(m.time,'monotonic_ns',side_effect=timestamp):
                first=threading.Thread(target=writer);second=threading.Thread(target=cleanup)
                first.start();self.assertTrue(entered.wait(3));second.start();self.assertTrue(cleaning.wait(3));release.set()
                first.join(3);second.join(3)
            self.assertFalse(first.is_alive() or second.is_alive());self.assertEqual(errors,[])
            value=json.loads(receipt.read_text());self.assertTrue(value['cleanup_started'])
            self.assertEqual(value['compile_stages']['gateway_control'],{'started_monotonic_ns':100})

    def test_native_owned_compiler_is_stopped_during_read_and_resumed_after_du_failure(self):
        for case,stage,fail_read in ((case,stage,fail) for case,plan in m.COMPILE_PLANS.items()
                                    for stage in plan[:3] for fail in (False,True)):
            with self.subTest(case=case,stage=stage,fail_read=fail_read),tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
                work=Path(directory);receipt=work/'receipt.json';owner={'case':case,'project':'addp-metrics-t2-'+'a'*32,'work':directory}
                predecessors=m.COMPILE_PLANS[case][:m.COMPILE_PLANS[case].index(stage)]
                receipt.write_text(json.dumps({**owner,'compile_stages':{k:compile_history()[k] for k in predecessors}}))
                # Keep mutating until the observer returns from the real pause/resume path.
                go=work/'go';go.write_text('#!'+sys.executable+'\n'+'''import os
from pathlib import Path
import time

p = Path(os.environ["STABLE_FIXTURE_WORK"])
counter = 0
while not (p/"sample_finished").exists():
    (p/"counter").write_text(str(counter))
    (p/"volatile").write_bytes(b"x"*128)
    (p/"volatile").unlink()
    counter += 1
    time.sleep(.02)
(p/"resumed").touch()
''');go.chmod(0o700)
                errors=[];readings=[];failure=m.BudgetFailure('first_du_failure','private_directory_size','command_failed')
                def observe():
                    try:
                        end=time.monotonic()+4
                        while not (work/'counter').exists():
                            if time.monotonic()>=end:raise RuntimeError('fixture_not_ready')
                            time.sleep(.005)
                        readings.append(m.owned_sample(owner,receipt))
                    except BaseException as error:errors.append(error)
                    finally:(work/'sample_finished').touch()
                def read(latest,end,**kwargs):
                    self.assertTrue(m.quiescent(m.checked_group(latest['compile_group'],end)))
                    before=(work/'counter').read_bytes();time.sleep(.03)
                    self.assertEqual(before,(work/'counter').read_bytes())
                    if fail_read:raise failure
                    return {'work_bytes':sum(x.stat().st_size for x in work.iterdir() if x.is_file())}
                observer=threading.Thread(target=observe)
                with patch.object(m,'sample',side_effect=read):
                    observer.start()
                    try:m.run_owned_compile(receipt,stage,['go','test','-c','./processmetrics','-o',str(work/'out')],work,dict(os.environ,PATH=directory+os.pathsep+os.environ['PATH'],STABLE_FIXTURE_WORK=directory),timeout=5)
                    finally:observer.join(5)
                self.assertFalse(observer.is_alive());self.assertEqual(errors,[failure] if fail_read else [])
                coordination=(failure.detail if fail_read else readings[0])['compile_coordination']
                self.assertTrue(coordination['stop_sent'])
                self.assertTrue(coordination['resumed'])
                self.assertTrue((work/'resumed').is_file())
                raw=json.loads(receipt.read_text());self.assertNotIn('compile_group',raw)
                self.assertEqual(raw['compile_stages'][stage]['exit_code'],0)

    def test_native_timeout_reaps_owned_group_without_completing_the_stage(self):
        with tempfile.TemporaryDirectory() as directory:
            work=Path(directory);receipt=work/'receipt.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            go=work/'go';go.write_text('#!'+sys.executable+'\nimport os,time,pathlib\np=pathlib.Path(os.environ["STABLE_FIXTURE_WORK"])\n(p/"pid").write_text(str(os.getpid()))\ntime.sleep(10)\n');go.chmod(0o700)
            with self.assertRaises(subprocess.TimeoutExpired):
                m.run_owned_compile(receipt,'gateway_control',['go','test','-c','./processmetrics'],work,
                    dict(os.environ,PATH=directory+os.pathsep+os.environ['PATH'],STABLE_FIXTURE_WORK=directory),timeout=1.5)
            value=json.loads(receipt.read_text());self.assertNotIn('compile_group',value)
            self.assertEqual(m.compile_stages_observation(value['compile_stages'], 'http-quality')['stages']['gateway_control']['status'],'incomplete')
            self.assertEqual(m.process_rows(m.time.monotonic()+1,int((work/'pid').read_text())),[])

    def test_native_cleanup_handoff_terminates_and_reaps_before_private_removal(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);(root/'gateway').mkdir();receipt=root/'receipt.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            go=root/'go';go.write_text('#!'+sys.executable+'\nimport time,pathlib,os\np=pathlib.Path(os.environ["STABLE_FIXTURE_WORK"])\n(p/"ready").touch()\ntime.sleep(10)\n');go.chmod(0o700)
            gate=Path(m.__file__).with_name('monitor-metrics-gate.sh').read_text()
            body=gate[gate.index('python3 - "$ROOT_DIR/scripts/test/metrics-http-budget.py"'):gate.index('chmod 755 "$WORK_DIR/control.test"')]
            body=body.replace('$ROOT_DIR/scripts/test/metrics-http-budget.py',str(Path(m.__file__)))
            env=dict(os.environ,ADDP_HTTP_BUDGET_RECEIPT=str(receipt),ROOT_DIR=directory,WORK_DIR=directory,control_arch='amd64',
                     STABLE_FIXTURE_WORK=directory,PATH=directory+os.pathsep+os.environ['PATH'])
            caller=subprocess.Popen(['bash','-ec',body],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,start_new_session=True)
            try:
                end=time.monotonic()+4
                while not (root/'ready').exists():
                    if time.monotonic()>=end:raise RuntimeError('fixture_not_ready')
                    time.sleep(.005)
                with open(str(receipt)+'.lock','a') as lock:value=m.begin_cleanup(receipt,lock.fileno())
                stdout,stderr=caller.communicate(timeout=3)
                self.assertEqual(caller.returncode,143,stderr);self.assertEqual(value['compile_group']['state'],'terminated')
                self.assertEqual(m.process_rows(time.monotonic()+1,value['compile_group']['pid']),[])
                self.assertTrue(root.exists())  # Deletion is only permitted after this ack.
            finally:
                if caller.poll() is None:
                    proof=json.loads(receipt.read_text()).get('compile_group')
                    if proof and proof['state']=='active':m.terminate_group(proof,time.monotonic()+2)
                    os.killpg(caller.pid,m.signal.SIGTERM);caller.communicate(timeout=3)

    def test_five_stages_keep_order_history_and_no_dual_receipt_fields(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'receipt.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            with patch.object(m.time,'monotonic_ns',side_effect=[100,150,200,250,300,350,400,450,500,550]):
                for stage in m.COMPILE_STAGES:
                    m.record_compile_boundary(receipt,stage,'start');m.record_compile_boundary(receipt,stage,'finish',0)
            raw=json.loads(receipt.read_text());self.assertEqual(raw['compile_stages'],compile_history())
            self.assertNotIn('process_compile',raw)
            observed=m.compile_stages_observation(raw['compile_stages'], 'http-quality')
            self.assertEqual(observed['status'],'valid');self.assertEqual(list(observed['stages']),list(m.COMPILE_STAGES))
            self.assertTrue(all(p['status']=='finished' for p in observed['stages'].values()))
            for invalid in [False,[],{'unknown':{}},{'http_query':compile_history()['http_query']},
                            {**compile_history(),'process_source':{'started_monotonic_ns':100}},
                            {**compile_history(),'http_query':{**compile_history()['http_query'],'started_monotonic_ns':149}},
                            {**compile_history(),'process_source':{**compile_history()['process_source'],'exit_code':17}}]:
                self.assertEqual(m.compile_stages_observation(invalid, 'http-quality'),{'status':'invalid','stages':{}})
            for stage in (*m.COMPILE_STAGES,'unknown'):
                with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):m.record_compile_boundary(receipt,stage,'start')
            receipt.write_text(json.dumps({'compile_stages':False}))
            with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):m.record_compile_boundary(receipt,'process_source','start')
            receipt.write_text(json.dumps({'process_compile':{'started_monotonic_ns':1}}))
            with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):m.record_compile_boundary(receipt,'process_source','start')

    def test_all_http_compilation_includes_the_unconditional_window_preparation(self):
        import runpy
        self.assertEqual(m.COMPILE_STAGES, ('gateway_control','process_source','resource_windows','http_query','http_alert'))
        path=Path(m.__file__).with_name('monitor-metrics-probe.py')
        nodes=ast.parse(path.read_text()).body
        windows=[i for i,n in enumerate(nodes) if isinstance(n,ast.Assign) and
                 isinstance(n.value,ast.Call) and isinstance(n.value.func,ast.Name) and n.value.func.id=='check_resource_windows']
        self.assertEqual(len(windows),1,'window preparation must run once, unconditionally at module scope')
        following=next(i for i,n in enumerate(nodes) if isinstance(n,ast.If) and
                       any(isinstance(c,ast.Call) and isinstance(c.func,ast.Name) and c.func.id=='prepare_http_test_binaries' for c in ast.walk(n)))
        self.assertLess(windows[0],following)
        compile_go=Mock()
        with tempfile.TemporaryDirectory() as directory,patch.dict(os.environ,{'ADDP_HTTP_BUDGET_RECEIPT':directory+'/receipt.json'}),patch.object(runpy,'run_path',return_value={'run_owned_compile':compile_go}),patch.object(subprocess,'run') as execute:
            work=Path(directory)
            self.assertEqual(prepare_function(work,'check_resource_windows')(), work/'resource-windows.test')
            prepare_function(work)()
            self.assertEqual([c.args[1] for c in compile_go.call_args_list],['resource_windows','http_query','http_alert'])
            first=compile_go.call_args_list[0]
            self.assertEqual(first.args[0],work/'receipt.json')
            self.assertEqual(first.args[2],['go','test','-c','./internal/resourcequery','-o',str(work/'resource-windows.test')])
            self.assertEqual(first.args[3],path.resolve().parents[2]/'monitor/backend')
            self.assertEqual(first.args[4],dict(os.environ,GOWORK='off'))
            self.assertEqual(first.kwargs,{'timeout':180})
            execute.assert_called_once()
            self.assertEqual(execute.call_args.args[0][0],str(work/'resource-windows.test'))
            self.assertEqual(execute.call_args.kwargs['timeout'],60)

    def test_case_contract_rejects_missing_unknown_changed_and_wrong_stage(self):
        for case in (None, 'unknown', [], 'mtls-preflight', 'http-quality'):
            with self.subTest(case=case),tempfile.TemporaryDirectory() as directory:
                receipt=Path(directory)/'owner.json'
                owner={'case':case,'project':'owned','work':directory}
                receipt.write_text(json.dumps(owner))
                if not isinstance(case,str) or case not in m.COMPILE_PLANS:
                    self.assertEqual(m.compile_stages_observation({},case),{'status':'invalid','stages':{}})
                    with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):
                        m.record_compile_boundary(receipt,'gateway_control','start')
                    continue
                # Neither case may skip the newly owned preparation.
                with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):
                    m.record_compile_boundary(receipt,'resource_windows','start')
                for stage in m.COMPILE_PLANS[case]:
                    m.record_compile_boundary(receipt,stage,'start')
                    m.record_compile_boundary(receipt,stage,'finish',0)
                value=json.loads(receipt.read_text())
                observed=m.compile_stages_observation(value['compile_stages'],case)
                self.assertEqual(observed['status'],'valid')
                self.assertTrue(all(p['status']=='finished' and p['exit_code']==0 for p in observed['stages'].values()))
                with self.assertRaisesRegex(RuntimeError,'case_changed'):
                    m.update_receipt(receipt,lambda value:value.update(case='mtls-preflight' if case=='http-quality' else 'http-quality'))
                self.assertEqual(json.loads(receipt.read_text()),value)
                if case=='mtls-preflight':
                    with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):
                        m.record_compile_boundary(receipt,'process_source','start')
                    self.assertEqual(m.compile_stages_observation(value['compile_stages'],'http-quality')['status'],'invalid')
                else:
                    self.assertEqual(m.compile_stages_observation(value['compile_stages'],'mtls-preflight')['status'],'invalid')

    def test_window_preparation_failure_never_executes_a_stale_binary(self):
        import runpy
        for failure in (subprocess.CalledProcessError(17,['owned']),subprocess.CalledProcessError(-15,['owned']),subprocess.TimeoutExpired('owned',180),KeyboardInterrupt()):
            with self.subTest(kind=type(failure).__name__),patch.object(runpy,'run_path',return_value={'run_owned_compile':Mock(side_effect=failure)}) as load,patch.object(subprocess,'run') as execute:
                with self.assertRaises(type(failure)) as caught:prepare_function(Path('/tmp/owned'),'check_resource_windows')()
                self.assertIs(caught.exception,failure)
                execute.assert_not_called()
                self.assertEqual(load.return_value['run_owned_compile'].call_count,1)

    def test_window_stage_is_required_before_http_query_and_after_successful_source(self):
        stages=compile_history()
        self.assertIn('resource_windows',stages)
        omitted={k:v for k,v in stages.items() if k!='resource_windows'}
        self.assertEqual(m.compile_stages_observation(omitted, 'http-quality'),{'status':'invalid','stages':{}})
        failed={**stages,'resource_windows':{**stages['resource_windows'],'exit_code':17}}
        self.assertEqual(m.compile_stages_observation(failed, 'http-quality'),{'status':'invalid','stages':{}})
        incomplete={'gateway_control':stages['gateway_control'],'process_source':stages['process_source'],'resource_windows':{'started_monotonic_ns':300}}
        observed=m.compile_stages_observation(incomplete, 'http-quality')
        self.assertEqual(observed['status'],'valid')
        self.assertEqual(observed['stages']['resource_windows']['status'],'incomplete')
        self.assertEqual(observed['stages']['http_query']['status'],'not_started')

    def test_both_formal_http_compile_calls_use_the_same_atomic_recorder(self):
        import runpy
        compile_go=Mock()
        with tempfile.TemporaryDirectory() as directory,patch.dict(os.environ,{'ADDP_HTTP_BUDGET_RECEIPT':directory+'/receipt.json'}),patch.object(runpy,'run_path',return_value={'run_owned_compile':compile_go}):
            prepare_function(Path(directory))()
        self.assertEqual([c.args[1] for c in compile_go.call_args_list],['http_query','http_alert'])
        self.assertEqual([c.args[2][3] for c in compile_go.call_args_list],['./internal/resourcequery','./internal/service'])
        self.assertTrue(all(c.args[4]['GOWORK']=='off' for c in compile_go.call_args_list))

    def test_probe_failure_signal_or_timeout_preserves_stage_and_stops_following_compile(self):
        import runpy
        for index in (0,1):
            for failure in (subprocess.CalledProcessError(17,['owned']),subprocess.CalledProcessError(-15,['owned']),subprocess.TimeoutExpired('owned',180)):
                with self.subTest(index=index,kind=type(failure).__name__),patch.object(runpy,'run_path',return_value={'run_owned_compile':Mock(side_effect=[None]*index+[failure])}) as load:
                    with self.assertRaises(type(failure)) as caught:prepare_function(Path('/tmp/owned'))()
                    self.assertIs(caught.exception,failure)
                    self.assertEqual(load.return_value['run_owned_compile'].call_count,index+1)

    def test_restore_failure_never_replaces_original_measurement_failure(self):
        proof={'stage':'process_source'};facts={};failure=m.BudgetFailure('first_du_failure','private_directory_size','command_failed')
        rows=[{'pid':1,'birth':'1','state':'T'}]
        with patch.object(m,'checked_group',return_value=rows),patch.object(m,'group_signal',side_effect=[None,RuntimeError('restore_failed')]):
            with self.assertRaises(m.BudgetFailure) as caught:
                with m.paused_compile(proof,m.time.monotonic()+4,facts):raise failure
        self.assertIs(caught.exception,failure);self.assertEqual(facts['resume_error'],'resume_failed')

    def test_config_publication_holds_the_sampler_lock_and_preserves_renderer_failure(self):
        gate = Path(m.__file__).with_name('monitor-metrics-gate.sh').read_text()
        body = gate.split("<<'PUBLISH_CONFIG'\n", 1)[1].split('\nPUBLISH_CONFIG', 1)[0]
        with tempfile.TemporaryDirectory() as directory:
            receipt = Path(directory) / 'owner.json'
            renderer = Path(directory) / 'render.py'
            owner = dict(project='test', work=directory)
            receipt.write_text(json.dumps(owner))
            renderer.write_text("""
import fcntl, os, sys
assert len(sys.argv) == 1
with open(os.environ['ADDP_HTTP_BUDGET_RECEIPT'] + '.lock', 'a') as lock:
    try:
        fcntl.flock(lock.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        sys.exit(17)
    sys.exit(18)
""")
            def publish():
                env = dict(os.environ, METRICS_T2_WORK=directory, METRICS_T2_PROJECT='test',
                           ADDP_HTTP_BUDGET_RECEIPT=str(receipt),
                           ADDP_HTTP_BUDGET_WORK_DEADLINE=str(time.monotonic() + 10))
                return subprocess.run([sys.executable, '-', m.__file__, str(renderer)], env=env,
                                      text=True, input=body, capture_output=True, timeout=5)
            first = publish()
            self.assertEqual(first.returncode, 17, first.stderr)
            with m.receipt_lock(receipt, time.monotonic() + 1) as acquired:
                self.assertTrue(acquired)
            for invalid in (dict(cleanup_started=True), dict(project='other'), dict(work='other')):
                receipt.write_text(json.dumps(owner | invalid))
                self.assertIn('handoff refused', publish().stderr)

    def test_directory_identity_is_relative_run_scoped_and_classifies_all_owned_locations(self):
        owner={'case':'http-quality','work':'/tmp/addp-metrics-t2.private','project':'addp-metrics-t2-'+'a'*32}
        for relative,category in [('', 'root'),('go-cache/hash','go_cache'),('go-tmp/go-build123/b1','go_tmp'),
                                  ('tmp/native','tmp'),('source/test','source'),('unknown/key','other'),
                                  ('postgres-auth','postgres_auth'),('postgres-auth/runtime/.addp-private-SECRET','postgres_auth'),
                                  ('tls','tls'),('tls/SECRET.pending','tls'),
                                  ('deployment','deployment'),('deployment/deep/SECRET.pending','deployment'),
                                  ('node-tls','node_tls'),('node-tls/SECRET.next','node_tls'),
                                  ('control','control'),('control/deep/SECRET.pending','control'),
                                  ('query-tls','query_tls'),('query-tls/SECRET.pending','query_tls')]:
            with self.subTest(category=category):
                path=(owner['work']+('/'+relative if relative else '')).encode()
                for stderr in [b'du: '+path+b': No such file or directory\n',
                               b"du: cannot access '"+path+b"': No such file or directory\n"]:
                    proof=m.directory_objects(stderr,owner)
                    self.assertEqual(proof,{'status':'parsed','objects':[{'category':category,'identity_sha256':
                        hashlib.sha256(owner['project'].encode()+b'\0'+relative.encode()).hexdigest()}]})
                    other={**owner,'work':'/different/addp-metrics-t2.private'}
                    self.assertEqual(proof,m.directory_objects(stderr.replace(owner['work'].encode(),other['work'].encode()),other))
                    self.assertNotEqual(proof,m.directory_objects(stderr,{**owner,'project':'addp-metrics-t2-'+'b'*32}))
                    self.assertNotIn(owner['work'],json.dumps(proof))
                    if relative and relative!=category:self.assertNotIn(relative+'"',json.dumps(proof))
                    self.assertNotIn('SECRET',json.dumps(proof))

    def test_preparation_categories_are_exact_first_components_without_new_reads(self):
        owner={'case':'http-quality','work':'/tmp/addp-metrics-t2.private','project':'owned'}
        for directory in ('postgres-auth','tls','deployment','node-tls','control','query-tls'):
            for relative in (directory+'-SECRET/item','unknown/'+directory+'/SECRET',directory.upper()+'/SECRET'):
                with self.subTest(relative=relative),patch.object(Path,'lstat',side_effect=AssertionError('no new filesystem read')),patch.object(m.subprocess,'check_output',side_effect=AssertionError('no new command')):
                    raw=b'du: '+os.fsencode(owner['work']+'/'+relative)+b': No such file or directory\n'
                    proof=m.directory_objects(raw,owner)
                    self.assertEqual(set(proof),{'status','objects'})
                    self.assertEqual(proof['objects'],[{'category':'other','identity_sha256':hashlib.sha256(b'owned\0'+relative.encode()).hexdigest()}])
                    self.assertNotIn('SECRET',json.dumps(proof));self.assertNotIn(owner['work'],json.dumps(proof))

    def test_preparation_category_bounds_mixed_and_malicious_paths_keep_original_states(self):
        owner={'case':'http-quality','work':'/tmp/addp-metrics-t2.private','project':'owned'};root=owner['work'].encode()
        good=b"du: cannot access '"+root+b"/postgres-auth/runtime/.addp-private-SECRET': No such file or directory\n"
        proof=m.directory_objects(good*8,owner)
        self.assertEqual(proof['status'],'parsed');self.assertEqual(len(proof['objects']),1)
        self.assertEqual(proof['objects'][0]['category'],'postgres_auth')
        self.assertEqual(m.directory_objects(good*9,owner),{'status':'over_budget','objects':[]})
        self.assertEqual(m.directory_objects(good+b'x'*4097,owner),{'status':'over_budget','objects':[]})
        for relative in (b'postgres-auth/../tls/SECRET',b'tls//SECRET',b'control/./SECRET',b'query-tls/SECRET\x00',b'deployment/SE"CRET'):
            raw=b'du: '+root+b'/'+relative+b': No such file or directory\n'
            self.assertEqual(m.directory_objects(raw,owner),{'status':'unparsed','objects':[]})
            mixed=m.directory_objects(good+raw,owner)
            self.assertEqual(mixed['status'],'partial');self.assertEqual(mixed['objects'],proof['objects'])
            self.assertNotIn('SECRET',json.dumps(mixed))

    def test_each_preparation_category_preserves_du_failure_without_retry_or_later_scan(self):
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            owner={'case':'http-quality','work':directory,'project':'addp-metrics-t2-'+'a'*32}
            for name,category in [('postgres-auth','postgres_auth'),('tls','tls'),('deployment','deployment'),
                                  ('node-tls','node_tls'),('control','control'),('query-tls','query_tls')]:
                raw=b'du: '+os.fsencode(directory+'/'+name+'/SECRET.pending')+b': No such file or directory\n'
                failure=subprocess.CalledProcessError(1,['du'],stderr=raw)
                with self.subTest(category=category),patch.object(m.time,'monotonic',return_value=0),patch.object(m.subprocess,'check_output',side_effect=[b'',failure]) as execute:
                    with self.assertRaises(m.BudgetFailure) as caught:m.sample(owner,4)
                self.assertEqual(str(caught.exception),'http_budget_sample_command_failed')
                self.assertEqual(caught.exception.detail['stage'],'private_directory_size')
                self.assertEqual(caught.exception.detail['exit_code'],1)
                self.assertEqual(caught.exception.detail['directory_error'],'path_disappeared')
                self.assertEqual(caught.exception.detail['directory_objects']['objects'][0]['category'],category)
                self.assertEqual(execute.call_count,2)
                self.assertEqual(execute.call_args.args[0],['du','-sk',directory])
                self.assertNotIn('SECRET',json.dumps(caught.exception.detail))

    def test_ambiguous_foreign_traversing_or_control_path_is_never_guessed(self):
        owner={'case':'http-quality','work':'/tmp/addp-metrics-t2.private','project':'owned'};root=owner['work'].encode()
        for path in [b'/foreign/key',root+b'-sibling/key',root+b'/../key',root+b'/./key',root+b'//key',
                     root+b"/key'quote",root+b'/key"quote',root+b'/key\\escape',root+b'/key\x00',root+b'/key\nline']:
            with self.subTest(path=path):
                proof=m.directory_objects(b'du: '+path+b': No such file or directory\n',owner)
                self.assertEqual(proof,{'status':'unparsed','objects':[]})
        good=b'du: '+root+b'/go-tmp/private: No such file or directory\n'
        self.assertEqual(m.directory_objects(good+b'unknown diagnostic\n',owner)['status'],'partial')
        self.assertEqual(m.directory_objects(good*8,owner)['status'],'parsed')
        self.assertEqual(m.directory_objects(good*9,owner),{'status':'over_budget','objects':[]})
        self.assertEqual(m.directory_objects(b'x'*4097,owner),{'status':'over_budget','objects':[]})

    def test_root_observation_never_follows_links_and_never_reads_after_deadline(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)/'root';owner={'case':'http-quality','work':str(root),'project':'owned'};stderr=b'du: unknown: No such file or directory\n'
            with patch.object(m.time,'monotonic',return_value=0):
                self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'missing')
                root.mkdir();self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'directory')
                root.rmdir();root.symlink_to(directory,target_is_directory=True)
                self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'other')
                with patch.object(Path,'lstat',side_effect=PermissionError('private-token')):
                    self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'unavailable')
            with patch.object(m.time,'monotonic',return_value=4),patch.object(Path,'lstat') as observe:
                self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'deadline');observe.assert_not_called()
            with patch.object(m.time,'monotonic',side_effect=[3.9,4.1]):
                self.assertEqual(m.directory_failure_diagnostic(stderr,owner,4)['root_observation'],'deadline')

    def test_actual_du_missing_owned_root_produces_only_closed_identity(self):
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            root=Path(directory)/'missing';owner={'case':'http-quality','work':str(root),'project':'owned'}
            result=subprocess.run(['du','-sk',str(root)],capture_output=True,env=dict(os.environ,LC_ALL='C'),timeout=2)
            self.assertNotEqual(result.returncode,0)
            with patch.object(m.time,'monotonic',return_value=0):proof=m.directory_failure_diagnostic(result.stderr,owner,4)
            self.assertEqual(proof['directory_error'],'path_disappeared');self.assertEqual(proof['root_observation'],'missing')
            self.assertEqual(proof['directory_objects']['status'],'parsed')
            self.assertEqual(proof['directory_objects']['objects'][0]['category'],'root')
            self.assertNotIn(directory,json.dumps(proof))

    def test_diagnostic_cost_is_counted_without_replacing_or_retrying_first_du_failure(self):
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            owner={'case':'http-quality','work':directory,'project':'addp-metrics-t2-'+'a'*32,'compile_stages':{'gateway_control':{'started_monotonic_ns':123}}}
            stderr=b"du: cannot access '"+directory.encode()+b"/go-tmp/private': No such file or directory\n"
            failure=subprocess.CalledProcessError(1,['du'],stderr=stderr)
            with patch.object(m.time,'monotonic',side_effect=[0,.1,.2,3.8,3.9,4.01,4.02]),patch.object(m.subprocess,'check_output',side_effect=[b'',failure]) as execute:
                with self.assertRaises(m.BudgetFailure) as caught:m.sample(owner,4)
            self.assertEqual(str(caught.exception),'http_budget_sample_command_failed')
            detail=caught.exception.detail
            self.assertEqual(detail['root_observation'],'deadline');self.assertEqual(detail['sample_seconds'],4.02)
            self.assertEqual(detail['command_seconds'],3.6);self.assertEqual(execute.call_count,2)
            self.assertEqual(detail['compile_stages_at_sample_read']['stages']['gateway_control'],{'status':'incomplete','started_monotonic_ns':123})
            self.assertEqual((detail['sample_started_monotonic_seconds'],detail['command_started_monotonic_seconds'],
                              detail['command_observed_exit_monotonic_seconds']),(0,.2,3.8))
            self.assertNotIn('private',json.dumps(detail['directory_objects']))

    def test_compile_boundary_is_atomic_preserves_owner_and_rejects_invented_completion(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'owner.json';owner={'case':'http-quality','project':'owned','work':directory,'cleanup_verified':False}
            receipt.write_text(json.dumps(owner))
            self.assertEqual(m.compile_observation(None),{'status':'not_started'})
            with patch.object(m.time,'monotonic_ns',side_effect=[100,150]):
                m.record_compile_boundary(receipt,'gateway_control','start');self.assertEqual(m.compile_observation(json.loads(receipt.read_text())['compile_stages']['gateway_control'])['status'],'incomplete')
                m.record_compile_boundary(receipt,'gateway_control','finish',17)
            result=json.loads(receipt.read_text());self.assertEqual({key:result[key] for key in owner},owner)
            self.assertEqual(m.compile_observation(result['compile_stages']['gateway_control']),{'status':'finished','started_monotonic_ns':100,'finished_monotonic_ns':150,'exit_code':17})
            self.assertFalse(receipt.with_suffix('.compile-pending').exists())
            for value in [{},'private',{'started_monotonic_ns':True},
                          {'started_monotonic_ns':100,'finished_monotonic_ns':99,'exit_code':0},
                          {**result['compile_stages']['gateway_control'],'secret':'private'},
                          {**result['compile_stages']['gateway_control'],'exit_code':256}]:
                self.assertEqual(m.compile_observation(value),{'status':'invalid'})
            for event,code in [('start',None),('finish',0)]:
                with self.assertRaisesRegex(RuntimeError,'boundary_invalid'):m.record_compile_boundary(receipt,'gateway_control',event,code)
            receipt.write_text(json.dumps({**owner,'cleanup_started':True}))
            with self.assertRaisesRegex(RuntimeError,'during_cleanup'):m.record_compile_boundary(receipt,'gateway_control','start')

    def test_standard_shell_records_real_success_and_nonzero_compile_without_starting_services(self):
        gate=Path(__file__).with_name('monitor-metrics-gate.sh').read_text()
        body=gate[gate.index('python3 - \"$ROOT_DIR/scripts/test/metrics-http-budget.py\"'):gate.index('chmod 755 "$WORK_DIR/control.test"')]
        for code in (0,17):
            with self.subTest(code=code),tempfile.TemporaryDirectory() as directory:
                root=Path(directory);(root/'gateway').mkdir();receipt=root/'owner.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
                go=root/'go';go.write_text('#!/bin/sh\nexit '+str(code)+'\n');go.chmod(0o700)
                # Only the existing shell fragment is executed, with a tiny Go stub.
                env=dict(os.environ,ADDP_HTTP_BUDGET_RECEIPT=str(receipt),ROOT_DIR=directory,WORK_DIR=directory,
                         PATH=directory+os.pathsep+os.environ['PATH'],control_arch='amd64')
                # The helper itself remains the checked-out production implementation.
                body_under_test=body.replace('$ROOT_DIR/scripts/test/metrics-http-budget.py',str(Path(m.__file__)))
                result=subprocess.run(['bash','-ec',body_under_test],env=env,capture_output=True,timeout=5)
                self.assertEqual(result.returncode,code,result.stderr)
                proof=m.compile_observation(json.loads(receipt.read_text())['compile_stages']['gateway_control'])
                self.assertEqual(proof['status'],'finished');self.assertEqual(proof['exit_code'],code)

    def test_cancelled_shell_keeps_start_without_inventing_a_compile_finish(self):
        gate=Path(__file__).with_name('monitor-metrics-gate.sh').read_text()
        body=gate[gate.index('python3 - \"$ROOT_DIR/scripts/test/metrics-http-budget.py\"'):gate.index('chmod 755 "$WORK_DIR/control.test"')]
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);(root/'gateway').mkdir();receipt=root/'owner.json'
            receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            # The compile adapter consumes stdin via heredoc; wait for cancellation independently of EOF.
            go=root/'go';go.write_text(f'#!{sys.executable}\nimport time\nprint("compiling",flush=True)\ntime.sleep(10)\n');go.chmod(0o700)
            env=dict(os.environ,ADDP_HTTP_BUDGET_RECEIPT=str(receipt),ROOT_DIR=directory,WORK_DIR=directory,
                     PATH=directory+os.pathsep+os.environ['PATH'],control_arch='amd64')
            child=subprocess.Popen(['bash','-ec',body.replace('$ROOT_DIR/scripts/test/metrics-http-budget.py',str(Path(m.__file__)))],
                                   env=env,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,start_new_session=True)
            try:
                # Fixture startup includes the bounded four-second launch handoff.
                self.assertTrue(select.select([child.stdout],[],[],5)[0]);self.assertEqual(child.stdout.readline(),b'compiling\n')
                os.killpg(child.pid,m.signal.SIGTERM);child.communicate(timeout=5)
                proof=m.compile_observation(json.loads(receipt.read_text())['compile_stages']['gateway_control'])
                self.assertEqual(proof['status'],'incomplete');self.assertNotIn('finished_monotonic_ns',proof)
            finally:
                if child.poll() is None:os.killpg(child.pid,m.signal.SIGKILL);child.communicate(timeout=3)

    def test_cleanup_cannot_delete_during_an_active_sample(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'owned','work':directory};receipt.write_text(json.dumps(owner))
            entered=threading.Event();release=threading.Event();cleaning=threading.Event();deleted=threading.Event();errors=[]
            acquire=m.acquire_lock
            def observe(fd,end,stage,stopped):
                if stage=='cleanup_handoff':cleaning.set()
                return acquire(fd,end,stage,stopped)
            def read(*args):
                entered.set()
                if not release.wait(2):raise RuntimeError('test_release_missing')
                return {'duration_seconds':.01}
            def sample():
                try:m.owned_sample(owner,receipt)
                except BaseException as error:errors.append(error)
            def cleanup():
                try:
                    with open(str(receipt)+'.lock','a') as lock:
                        m.begin_cleanup(receipt,lock.fileno());deleted.set()
                except BaseException as error:errors.append(error)
            with patch.object(m,'sample',side_effect=read),patch.object(m,'acquire_lock',side_effect=observe):
                first=threading.Thread(target=sample);second=threading.Thread(target=cleanup)
                try:
                    first.start();self.assertTrue(entered.wait(2));second.start();self.assertTrue(cleaning.wait(2))
                    self.assertFalse(deleted.is_set());self.assertTrue(json.loads(receipt.read_text())['cleanup_started'])
                finally:
                    release.set();first.join(3)
                    if second.ident is not None:second.join(3)
                self.assertFalse(first.is_alive() or second.is_alive());self.assertFalse(errors);self.assertTrue(deleted.is_set())

    def test_cleanup_first_stops_new_sampling_without_waiting_for_deletion(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'owned','work':directory};receipt.write_text(json.dumps(owner))
            with open(str(receipt)+'.lock','a') as lock,patch.object(m,'sample') as read:
                m.begin_cleanup(receipt,lock.fileno())
                self.assertIsNone(m.owned_sample(owner,receipt));read.assert_not_called()
                with open(str(receipt)+'.lock','a') as other:
                    with self.assertRaises(BlockingIOError):m.fcntl.flock(other,m.fcntl.LOCK_EX|m.fcntl.LOCK_NB)

    def test_waiting_for_lock_reduces_the_real_command_budget(self):
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':directory};receipt.write_text(json.dumps(owner))
            with patch.object(m.time,'monotonic',return_value=10) as clock:
                def acquire(fd,end,stage,stopped):
                    self.assertEqual(end,14);clock.return_value=11;return True
                with patch.object(m,'acquire_lock',side_effect=acquire),patch.object(m.subprocess,'check_output',side_effect=[b'',b'0\n']) as execute:
                    result=m.owned_sample(owner,receipt)
                self.assertEqual(result['lock_wait_seconds'],1)
                self.assertEqual([c.kwargs['timeout'] for c in execute.call_args_list],[3,3])

    def test_handoff_wait_uses_original_sample_deadline_and_rejects_foreign_owner(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'owned','work':directory};receipt.write_text(json.dumps(owner))
            with patch.object(m.time,'monotonic',side_effect=[0,4]),patch.object(m,'sample') as read:
                with self.assertRaisesRegex(m.BudgetFailure,'handoff_deadline'):m.owned_sample(owner,receipt)
                read.assert_not_called()
            receipt.write_text(json.dumps({**owner,'project':'foreign'}))
            with self.assertRaisesRegex(RuntimeError,'ownership_invalid'):m.owned_sample(owner,receipt)

    def test_real_read_failure_releases_lock_and_cleanup_keeps_original_120_seconds(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'owned','work':directory};receipt.write_text(json.dumps(owner))
            failure=m.BudgetFailure('http_budget_sample_command_failed','inspect','command_failed',exit_code=1)
            with patch.object(m,'sample',side_effect=failure):
                with self.assertRaises(m.BudgetFailure) as caught:m.owned_sample(owner,receipt)
            self.assertIs(caught.exception,failure)
            with open(str(receipt)+'.lock','a') as lock,patch.object(m.time,'monotonic',return_value=100):
                value=m.begin_cleanup(receipt,lock.fileno())
                self.assertEqual(value['cleanup_deadline_monotonic'],220)

    def test_cleanup_lock_timeout_is_failed_without_unbounded_wait(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            with open(str(receipt)+'.lock','a') as lock,patch.object(m.time,'monotonic',return_value=0):
                original=m.acquire_lock
                def exhausted(fd,end,stage,stopped):
                    if stage=='cleanup_handoff':raise m.BudgetFailure('http_budget_handoff_deadline',stage,'deadline')
                    return original(fd,end,stage,stopped)
                with patch.object(m,'acquire_lock',side_effect=exhausted),self.assertRaisesRegex(m.BudgetFailure,'handoff_deadline'):m.begin_cleanup(receipt,lock.fileno())
            value=json.loads(receipt.read_text());self.assertFalse(value['cleanup_verified']);self.assertEqual(value['cleanup_deadline_monotonic'],120)

    def test_unlock_failure_does_not_mask_the_first_real_read_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';owner={'case':'http-quality','project':'owned','work':directory};receipt.write_text(json.dumps(owner))
            failure=m.BudgetFailure('http_budget_sample_command_failed','inspect','command_failed',exit_code=1)
            with patch.object(m,'sample',side_effect=failure),patch.object(m.fcntl,'flock',side_effect=[None,OSError('private-token')]):
                with self.assertRaises(m.BudgetFailure) as caught:m.owned_sample(owner,receipt)
            self.assertIs(caught.exception,failure)

    def test_shell_holds_cleanup_lock_after_python_returns(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt=Path(directory)/'ownership.json';receipt.write_text(json.dumps({'case':'http-quality','project':'owned','work':directory}))
            script='''exec 9>"$1.lock"
python3 - "$1" "$2" <<'PYLOCK'
import runpy,sys
from pathlib import Path
runpy.run_path(sys.argv[2])['begin_cleanup'](Path(sys.argv[1]),9)
PYLOCK
echo locked
read -r release
'''
            child=subprocess.Popen(['bash','-c',script,'fixture',str(receipt),str(Path(m.__file__))],stdin=subprocess.PIPE,stdout=subprocess.PIPE,text=True)
            try:
                self.assertEqual(child.stdout.readline().strip(),'locked')
                with open(str(receipt)+'.lock','a') as lock:
                    with self.assertRaises(BlockingIOError):m.fcntl.flock(lock,m.fcntl.LOCK_EX|m.fcntl.LOCK_NB)
                child.communicate('release\n',timeout=3);self.assertEqual(child.returncode,0)
                with open(str(receipt)+'.lock','a') as lock:m.fcntl.flock(lock,m.fcntl.LOCK_EX|m.fcntl.LOCK_NB)
            finally:
                if child.poll() is None:child.kill();child.communicate()

    def test_directory_diagnostic_is_closed_bounded_and_never_retains_text(self):
        secret=b'/private/credential-do-not-log'
        cases=[(b'du: '+secret+b': No such file or directory\n','path_disappeared'),
               (b'du: '+secret+b': Permission denied\n','permission_denied'),
               (b'du: '+secret+b': Operation not permitted\n','permission_denied'),
               (b'du: '+secret+b': Input/output error\n','io_error'),
               (b'du: '+secret+b': private failure\n','unclassified'),
               (b'\xff','unclassified'),
               (b'','empty'),(b'x'*4097,'over_budget'),
               (b'du: a: No such file or directory\ndu: b: Permission denied\n','mixed'),
               (b'du: a: No such file or directory\nunknown\n','mixed')]
        for stderr,expected in cases:
            with self.subTest(expected=expected):
                result=m.directory_failure_diagnostic(stderr)
                self.assertEqual(result,{'directory_error':expected,'stderr_bytes':len(stderr),'stderr_over_budget':len(stderr)>4096})
                self.assertNotIn('credential',json.dumps(result))
        suffix=b': No such file or directory\n'
        exact=b'du: '+b'x'*(4096-4-len(suffix))+suffix
        self.assertEqual(len(exact),4096)
        self.assertEqual(m.directory_failure_diagnostic(exact)['directory_error'],'path_disappeared')

    def test_private_directory_failure_preserves_same_deadline_and_separate_timings(self):
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            failure=subprocess.CalledProcessError(1,['du','-sk','private-command'],stderr=b'du: private-token: No such file or directory\n')
            with patch.object(m.time,'monotonic',side_effect=[10,10.2,10.5,11.25,11.3,11.35,11.4]),patch.object(m.subprocess,'check_output',side_effect=[b'',failure]) as command:
                with self.assertRaises(m.BudgetFailure) as caught:m.sample({'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':directory},14)
            facts=caught.exception.detail
            self.assertEqual(facts['stage'],'private_directory_size')
            self.assertEqual(facts['kind'],'command_failed')
            self.assertEqual(facts['exit_code'],1)
            self.assertEqual(facts['directory_error'],'path_disappeared')
            self.assertEqual((facts['command_seconds'],facts['sample_seconds'],facts['command_budget_seconds']),(.75,1.4,3.5))
            self.assertEqual([c.kwargs['timeout'] for c in command.call_args_list],[4,3.5])
            self.assertNotIn('env',command.call_args_list[0].kwargs)
            self.assertEqual(command.call_args_list[1].kwargs['env']['LC_ALL'],'C')
            self.assertEqual(command.call_count,2)
            self.assertNotIn('private-token',str(caught.exception)+json.dumps(facts))

    def test_directory_timeout_or_spawn_failure_keeps_shared_budget_without_raw_error(self):
        for error,kind,finish in ((subprocess.TimeoutExpired('private-command',3.5,stderr=b'private-token'),'deadline',4),
                                  (OSError('private-token'),'command_unavailable',.75)):
            with self.subTest(kind=kind),tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
                with patch.object(m.time,'monotonic',side_effect=[0,.2,.5,finish]),patch.object(m.subprocess,'check_output',side_effect=[b'',error]) as command:
                    with self.assertRaises(m.BudgetFailure) as caught:m.sample({'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':directory},4)
                facts=caught.exception.detail
                self.assertEqual(facts['kind'],kind)
                self.assertEqual((facts['command_seconds'],facts['sample_seconds'],facts['command_budget_seconds']),(finish-.5,finish,3.5))
                self.assertEqual(command.call_count,2)
                self.assertEqual(command.call_args.kwargs['timeout'],3.5)
                self.assertNotIn('private-token',json.dumps(facts)+str(caught.exception))

    def phase_record(self, limit, healthy=True):
        return {'phase':'healthy' if healthy else 'failure','failure_attempts':limit,'healthy_attempts':limit if healthy else 0,
                'failure_limit':limit,'healthy_limit':limit,'failure_last_ms':178000,'healthy_last_ms':390000 if healthy else None}

    def put_traffic(self, source, key, limit, healthy=True):
        stem={'go':'process-1.json','python_1':'python-1','python_2':'python-2'}[key]
        proof=self.phase_record(limit,healthy)
        (source/(stem+'.http-load.json')).write_text(json.dumps(proof))
        (source/(stem+'.requests')).write_text(str(limit*(2 if healthy else 1)))
        return proof

    def test_early_go_failure_keeps_phase_counts_without_entering_python(self):
        with tempfile.TemporaryDirectory() as directory:
            source=Path(directory);self.put_traffic(source,'go',90,False)
            result=m.request_traffic(source)
            self.assertEqual(result['request_counts'],{'go':90,'python':[0,0],'total':90})
            self.assertIsNone(result['request_phases']['python_1'])
            self.assertFalse(m.complete_request_traffic(result['request_counts'],result['request_phases']))

    def test_three_sources_need_both_phases_with_matching_original_total(self):
        with tempfile.TemporaryDirectory() as directory:
            source=Path(directory)
            for key,limit in (('go',90),('python_1',45),('python_2',15)):self.put_traffic(source,key,limit)
            result=m.request_traffic(source)
            self.assertEqual(result['request_counts'],{'go':180,'python':[90,30],'total':300})
            self.assertTrue(m.complete_request_traffic(result['request_counts'],result['request_phases']))
            result['request_counts']['go']-=1
            self.assertFalse(m.complete_request_traffic(result['request_counts'],result['request_phases']))

    def test_phase_receipts_reject_missing_corrupt_extra_secret_and_mismatched_counts(self):
        with tempfile.TemporaryDirectory() as directory:
            source=Path(directory);(source/'process-1.json').write_text('{}')
            with self.assertRaisesRegex(RuntimeError,'phase_missing'):m.request_traffic(source)
            for change in ('invalid-json','extra','bool','over','clock','mismatch'):
                with self.subTest(change=change):
                    proof=self.put_traffic(source,'go',90)
                    if change=='extra':proof['credential']='never-log-this'
                    if change=='bool':proof['healthy_attempts']=True
                    if change=='over':proof['healthy_attempts']=91
                    if change=='clock':proof['healthy_last_ms']=-1
                    (source/'process-1.json.http-load.json').write_text('never-log-this' if change=='invalid-json' else json.dumps(proof))
                    if change=='mismatch':(source/'process-1.json.requests').write_text('179')
                    with self.assertRaises(RuntimeError) as caught:m.request_traffic(source)
                    self.assertNotIn('never-log-this',str(caught.exception))

    def test_cleanup_collects_actual_phase_files_after_stopping_sources_before_removal(self):
        gate=Path(__file__).with_name('monitor-metrics-gate.sh').read_text()
        cleanup=gate.split('cleanup(){',1)[1].split('\ntrap cleanup EXIT',1)[0]
        body=cleanup.split("<<'REQUEST_TRAFFIC'\n",1)[1].split('\nREQUEST_TRAFFIC',1)[0]
        self.assertLess(cleanup.index('compose '+CLEANUP_DOWN),cleanup.index("<<'REQUEST_TRAFFIC'"))
        self.assertLess(cleanup.index('\nREQUEST_TRAFFIC\n'),cleanup.index('rm -rf "$WORK_DIR"'))
        with tempfile.TemporaryDirectory() as directory:
            work=Path(directory);source=work/'source';source.mkdir();receipt=work/'receipt.json'
            self.put_traffic(source,'go',90,False);receipt.write_text(json.dumps({'case':'http-quality','work':str(work)}))
            result=subprocess.run(['python3','-',str(receipt),str(Path(m.__file__))],input=body,capture_output=True,text=True,timeout=5)
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertEqual(json.loads(receipt.read_text())['request_counts']['go'],90)
            value={'stage':'imports','status':'failed','error':'module_missing','exit_code':None,'log_bytes':0,'log_over_budget':False,'component':'unknown','checkpoint':'none','versions':{},'dependency_mount':{'noexec':False,'nosuid':True,'nodev':True},'native_imported':False}
            (source/'python-1.startup.json').write_text(json.dumps(value))
            result=subprocess.run(['python3','-',str(receipt),str(Path(m.__file__))],input=body,capture_output=True,text=True,timeout=5)
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertEqual(json.loads(receipt.read_text())['python_sources']['startup']['python_1'],value)
            (source/'process-1.json.http-load.json').write_text('{"credential":"never-log-this"}')
            previous=json.loads(receipt.read_text());previous.pop('python_sources');receipt.write_text(json.dumps(previous))
            result=subprocess.run(['python3','-',str(receipt),str(Path(m.__file__))],input=body,capture_output=True,text=True,timeout=5)
            self.assertEqual(result.returncode,1)
            self.assertEqual(json.loads(receipt.read_text())['request_traffic_error'],'invalid_or_missing_phase_receipt')
            self.assertEqual(json.loads(receipt.read_text())['python_sources']['startup']['python_1'],value)
            self.assertNotIn('never-log-this',result.stdout+result.stderr)

    def test_actual_cleanup_selects_all_owned_profiles_without_starting_services(self):
        gate=Path(__file__).with_name('monitor-metrics-gate.sh').read_text()
        body=gate.split('cleanup(){',1)[1].split('\ntrap cleanup EXIT',1)[0]
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);work=root/'work';work.mkdir();calls=root/'calls'
            script='''compose(){ printf 'compose %s\\n' "$*" >> "$CALLS"; }
docker(){ printf 'docker %s\\n' "$*" >> "$CALLS"; }
cleanup(){'''+body+'\nfalse\ncleanup\n'
            result=subprocess.run(['bash','-c',script],env=dict(os.environ,WORK_DIR=str(work),COMPOSE_PROJECT='owned',CALLS=str(calls),ADDP_HTTP_BUDGET_RECEIPT=''),capture_output=True,text=True,timeout=5)
            self.assertEqual(result.returncode,1)
            self.assertEqual(calls.read_text().splitlines(), [
                'compose logs --no-color --tail=60 prometheus metrics-source node-exporter gateway-control postgres',
                'compose '+CLEANUP_DOWN,
                'docker ps -aq --filter label=com.docker.compose.project=owned',
                'docker network ls -q --filter label=com.docker.compose.project=owned',
                'docker volume ls -q --filter label=com.docker.compose.project=owned',
            ])
            self.assertFalse(work.exists())

    def test_cpu_memory_write_reservations_and_stop_lines(self):
        self.assertEqual(m.resource_totals([row()],200,300)['private_write_upper_bytes'],16*1024**2+600)
        m.resource_totals([row(4,4*1024**3)],0,0)
        for rows,private,volume in [([row(4.01)],0,0),([row(1,4*1024**3+1)],0,0),([row()],2*1024**3,0),([row(0)],0,0),([row(1,0)],0,0)]:
            with self.assertRaises(RuntimeError):m.resource_totals(rows,private,volume)
        r=row();r['State']['OOMKilled']=True
        with self.assertRaises(RuntimeError):m.resource_totals([r],0,0)
        r=row();r['HostConfig']['Tmpfs']['/tmp']='mode=1777'
        with self.assertRaises(RuntimeError):m.resource_totals([r],0,0)

    def test_sample_keeps_four_second_absolute_deadline(self):
        with patch.object(m.time,'monotonic',side_effect=[0,4]),patch.object(m.subprocess,'check_output',return_value=b'') as command:
            with self.assertRaisesRegex(RuntimeError,'sample_deadline'):m.sample({'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':'/tmp/addp-metrics-t2.fixture'},4)
        self.assertEqual(command.call_args.kwargs['timeout'],4)

    def test_disappearing_container_reports_exact_step_without_retry_or_raw_error(self):
        ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':'/tmp/addp-metrics-t2.fixture'}
        inspected=row();inspected.update(Id='owned',Config={'Labels':{'com.docker.compose.service':'prometheus'}})
        inspected['State']['Running']=True
        secret=b'No such container: private-credential-do-not-log'
        for stage,outputs in [('inspect',[b'owned\n']),('volume_size',[b'owned\n',json.dumps([inspected]).encode()])]:
            with self.subTest(stage=stage):
                failure=subprocess.CalledProcessError(1,['private-command'],stderr=secret)
                with patch.object(m.time,'monotonic',return_value=0),patch.object(m.subprocess,'check_output',side_effect=outputs+[failure]) as command:
                    with self.assertRaises(m.BudgetFailure) as caught:m.sample(ownership,4)
                self.assertEqual(caught.exception.detail,{'stage':stage,'kind':'container_disappeared','exit_code':1,
                                 'command_seconds':0,'sample_seconds':0,'command_budget_seconds':4})
                self.assertEqual(command.call_count,len(outputs)+1)
                self.assertNotIn('private',str(caught.exception)+json.dumps(caught.exception.detail))
                self.assertTrue(all(call.kwargs['timeout']==4 for call in command.call_args_list))
                self.assertTrue(all(call.kwargs['stderr']==subprocess.PIPE for call in command.call_args_list))

    def test_sample_timeout_keeps_step_and_does_not_restart_budget(self):
        ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':'/tmp/addp-metrics-t2.fixture'}
        failure=subprocess.TimeoutExpired('private-command',4,stderr=b'private-credential')
        with patch.object(m.time,'monotonic',side_effect=[0,1,1,3]),patch.object(m.subprocess,'check_output',side_effect=[b'owned\n',failure]) as command:
            with self.assertRaises(m.BudgetFailure) as caught:m.sample(ownership,4)
        self.assertEqual(caught.exception.detail,{'stage':'inspect','kind':'deadline','command_seconds':2,
                         'sample_seconds':3,'command_budget_seconds':3})
        self.assertEqual([call.kwargs['timeout'] for call in command.call_args_list],[4,3])
        self.assertNotIn('private',str(caught.exception)+json.dumps(caught.exception.detail))

    def test_invalid_size_is_failed_with_its_stage_without_leaking_payload(self):
        inspected=row();inspected.update(Id='owned',Config={'Labels':{'com.docker.compose.service':'prometheus'}})
        inspected['State']['Running']=True
        with tempfile.TemporaryDirectory(prefix='addp-metrics-t2.') as directory:
            ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':directory}
            for stage,outputs in [('volume_size',[b'owned\n',json.dumps([inspected]).encode()]),('private_directory_size',[b''])]:
                with self.subTest(stage=stage),patch.object(m.time,'monotonic',return_value=0),patch.object(m.subprocess,'check_output',side_effect=outputs+[b'private-credential']):
                    with self.assertRaises(m.BudgetFailure) as caught:m.sample(ownership,4)
                self.assertEqual(caught.exception.detail,{'stage':stage,'kind':'invalid_size'})
                self.assertNotIn('credential',str(caught.exception)+json.dumps(caught.exception.detail))

    def test_resource_failure_preserves_exceeded_dimension_and_measurements(self):
        # A 2 GiB promtool one-off cannot be hidden beside the 2.75 GiB stack.
        with self.assertRaises(m.BudgetFailure) as caught:
            m.resource_totals([row(2.25,int(2.75*1024**3)),row(1,2*1024**3)],0,0)
        detail=caught.exception.detail
        self.assertEqual(detail['violations'],['memory'])
        self.assertEqual(detail['measurements']['memory_hard_limit_bytes'],int(4.75*1024**3))
        self.assertEqual(detail['measurements']['cpu_hard_limit'],3.25)

    def test_guard_failure_remains_failed_after_cleanup_and_is_visible_in_log_and_file(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);work=root/'addp-metrics-t2.fixture';work.mkdir()
            output=root/'report.json';ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':str(work),'compile_stages':{'gateway_control':{'started_monotonic_ns':123}}}
            child=Mock(pid=1234);child.poll.return_value=None
            def start(*args,**kwargs):
                receipt=Path(kwargs['env']['ADDP_HTTP_BUDGET_RECEIPT'])
                receipt.write_text(json.dumps(ownership))
                def cleanup(**kwargs):
                    shutil.rmtree(work)
                    receipt.write_text(json.dumps({**ownership,'cleanup_started':True,'cleanup_verified':True,
                        'compile_stages':{'gateway_control':{'started_monotonic_ns':123,'finished_monotonic_ns':150,'exit_code':143}}}))
                    return 143
                child.wait.side_effect=cleanup
                return child
            failure=m.BudgetFailure('http_budget_sample_command_failed','private_directory_size','command_failed',exit_code=1,
                                    command_seconds=.75,sample_seconds=1.25,command_budget_seconds=3.5,
                                    compile_stages_at_sample_read=m.compile_stages_observation(ownership['compile_stages'], 'http-quality'),
                                    **m.directory_failure_diagnostic(b'du: private-token: No such file or directory\n'))
            stdout=io.StringIO()
            with patch.object(m.sys,'argv',['budget','bash','scripts/test/monitor-metrics-gate.sh','--case=http-quality']),patch.dict(os.environ,{'ADDP_HTTP_BUDGET_REPORT':str(output)}),patch.object(m,'input_hashes',return_value={}),patch.object(m.subprocess,'Popen',side_effect=start) as launch,patch.object(m,'sample',side_effect=failure) as sample,patch.object(m.os,'killpg') as stop,redirect_stdout(stdout):
                self.assertEqual(m.main(),1)
            report=json.loads(output.read_text())
            self.assertEqual(report['result'],'failed')
            self.assertTrue(report['cleanup_verified'] and report['private_directory_removed'])
            self.assertEqual(report['failure_detail'],failure.detail)
            summary=json.loads(stdout.getvalue().split('HTTP functional budget result: ',1)[1].splitlines()[0])
            self.assertEqual(summary['failure_detail'],failure.detail)
            self.assertEqual(summary['error_code'],'http_budget_sample_command_failed')
            self.assertEqual(summary['compile_stages'],report['compile_stages'])
            self.assertEqual(report['compile_stages']['stages']['gateway_control']['status'],'finished')
            self.assertEqual(report['compile_stages']['stages']['gateway_control']['exit_code'],143)
            self.assertEqual(report['failure_detail']['compile_stages_at_sample_read']['stages']['gateway_control']['status'],'incomplete')
            self.assertNotIn('process_compile',report);self.assertNotIn('process_compile_at_sample_read',report['failure_detail'])
            self.assertNotIn('input_sha256',summary)
            self.assertNotIn('private-token',stdout.getvalue()+output.read_text())
            self.assertEqual(launch.call_count,1);self.assertEqual(sample.call_count,1)
            stop.assert_called_once_with(1234,m.signal.SIGTERM)

    def test_guard_failure_during_owned_cleanup_does_not_interrupt_cleanup_or_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);work=root/'addp-metrics-t2.fixture';work.mkdir();output=root/'report.json'
            ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':str(work)}
            child=Mock(pid=1234);child.poll.return_value=None;receipt=None
            def start(*args,**kwargs):
                nonlocal receipt
                receipt=Path(kwargs['env']['ADDP_HTTP_BUDGET_RECEIPT']);receipt.write_text(json.dumps(ownership))
                def cleanup(**kwargs):
                    shutil.rmtree(work);receipt.write_text(json.dumps({**ownership,'cleanup_started':True,'cleanup_verified':True}))
                    return 1
                child.wait.side_effect=cleanup
                return child
            def sample(*args):
                receipt.write_text(json.dumps({**ownership,'cleanup_started':True}))
                raise m.BudgetFailure('http_budget_sample_command_failed','inspect','command_failed',exit_code=1)
            with patch.object(m.sys,'argv',['budget','bash','scripts/test/monitor-metrics-gate.sh','--case=http-quality']),patch.dict(os.environ,{'ADDP_HTTP_BUDGET_REPORT':str(output)}),patch.object(m,'input_hashes',return_value={}),patch.object(m.subprocess,'Popen',side_effect=start),patch.object(m,'sample',side_effect=sample) as sampled,patch.object(m.os,'killpg') as stop,redirect_stdout(io.StringIO()):
                self.assertEqual(m.main(),1)
            stop.assert_not_called();self.assertEqual(sampled.call_count,1)
            report=json.loads(output.read_text())
            self.assertEqual(report['result'],'failed');self.assertTrue(report['cleanup_verified'])

    def test_preflight_zero_exit_needs_verified_tls_and_exact_zero_business_counts(self):
        history={k:v for k,v in compile_history().items() if k in m.COMPILE_PLANS['mtls-preflight']}
        for tls_ok,total,compiles,expected in [(True,0,history,0),(False,0,history,1),(True,1,history,1),
                (True,0,None,1),(True,0,{'resource_windows':history['resource_windows']},1),
                (True,0,{'gateway_control':history['gateway_control']},1),
                (True,0,{**history,'resource_windows':{**history['resource_windows'],'exit_code':17}},1)]:
            with self.subTest(tls=tls_ok,total=total),tempfile.TemporaryDirectory() as directory:
                root=Path(directory);work=root/'addp-metrics-t2.fixture';work.mkdir();output=root/'report.json'
                ownership={'case':'mtls-preflight','project':'addp-metrics-t2-'+'a'*32,'work':str(work)}
                child=Mock(pid=1234);child.poll.side_effect=[None,0]
                def start(*args,**kwargs):
                    receipt=Path(kwargs['env']['ADDP_HTTP_BUDGET_RECEIPT']);receipt.write_text(json.dumps(ownership))
                    def cleanup(**kwargs):
                        shutil.rmtree(work)
                        receipt.write_text(json.dumps({**ownership,'compile_stages':compiles,'cleanup_started':True,'cleanup_verified':True,'source_tls_proof':{'passed':tls_ok},'request_counts':{'go':total,'python':[0,0],'total':total}}))
                        return 0
                    child.wait.side_effect=cleanup
                    return child
                with patch.object(m.sys,'argv',['budget','bash','scripts/test/monitor-metrics-gate.sh','--case=mtls-preflight']),patch.dict(os.environ,{'ADDP_HTTP_BUDGET_REPORT':str(output)}),patch.object(m,'input_hashes',return_value={}),patch.object(m.subprocess,'Popen',side_effect=start),patch.object(m,'sample',return_value={'duration_seconds':0}),patch.object(m.time,'sleep'),redirect_stdout(io.StringIO()):
                    self.assertEqual(m.main(),expected)
                report=json.loads(output.read_text())
                self.assertEqual(report['case'],'mtls-preflight')
                self.assertEqual(report['result'],'passed' if expected==0 else 'failed')

    def test_full_http_zero_exit_needs_three_valid_reserved_recovery_receipts(self):
        phases={key:self.phase_record(limit) for key,limit in (('go',90),('python_1',45),('python_2',15))}
        counts={'go':180,'python':[90,30],'total':300}
        for proof,overdue,compiles,expected in ((phases,False,compile_history(),0),(None,False,compile_history(),1),
                ({**phases,'go':self.phase_record(90,False)},False,compile_history(),1),(phases,True,compile_history(),1),
                (phases,False,None,1),(phases,False,{'process_source':compile_history()['process_source']},1),
                (phases,False,{'unknown':{}},1)):
            with self.subTest(expected=expected,missing=proof is None),tempfile.TemporaryDirectory() as directory:
                root=Path(directory);work=root/'addp-metrics-t2.fixture';work.mkdir();output=root/'report.json'
                ownership={'case':'http-quality','project':'addp-metrics-t2-'+'a'*32,'work':str(work)}
                child=Mock(pid=1234);child.poll.side_effect=[None,0]
                def start(*args,**kwargs):
                    receipt=Path(kwargs['env']['ADDP_HTTP_BUDGET_RECEIPT']);receipt.write_text(json.dumps(ownership))
                    def cleanup(**kwargs):
                        shutil.rmtree(work)
                        receipt.write_text(json.dumps({**ownership,'compile_stages':compiles,'cleanup_verified':True,'request_counts':counts,'request_phases':proof,**({'cleanup_deadline_monotonic':0} if overdue else {})}))
                        return 0
                    child.wait.side_effect=cleanup
                    return child
                with patch.object(m.sys,'argv',['budget','bash','scripts/test/monitor-metrics-gate.sh','--case=http-quality']),patch.dict(os.environ,{'ADDP_HTTP_BUDGET_REPORT':str(output)}),patch.object(m,'input_hashes',return_value={}),patch.object(m.subprocess,'Popen',side_effect=start),patch.object(m,'sample',return_value={'duration_seconds':0}),patch.object(m.time,'sleep'),redirect_stdout(io.StringIO()):
                    self.assertEqual(m.main(),expected)
                self.assertEqual(json.loads(output.read_text())['result'],'passed' if expected==0 else 'failed')
                if compiles!=compile_history():self.assertEqual(json.loads(output.read_text())['error_code'],'http_compile_stages_unproven')
                if overdue:self.assertTrue(json.loads(output.read_text())['cleanup_overdue'])

    def test_existing_standard_case_is_wrapped_and_registered(self):
        root=Path(__file__).resolve().parents[2]
        self.assertIn('metrics-http-budget.py bash scripts/test/monitor-metrics-gate.sh $(MONITOR_METRICS_TEST_ARGS)',(root/'Makefile').read_text())
        gate=(root/'scripts/test/monitor-metrics-gate.sh').read_text()
        for name in ('python-http-agent','python-http-copilot','common-python/','metrics-http-budget.py'):
            self.assertIn(name,gate)
        probe=(root/'scripts/test/monitor-metrics-probe.py').read_text()
        self.assertIn("python-http-metrics-probe.py",probe)
