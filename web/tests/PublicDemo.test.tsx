import {render,screen,cleanup} from '@testing-library/react';
import {afterEach,it,expect,vi} from 'vitest';
import App from '../src/App';
import {OperationsDashboard} from '../src/app/OperationsDashboard';
afterEach(()=>{cleanup();vi.unstubAllEnvs();vi.unstubAllGlobals();});
it('keeps public package submission visible without watch controls',()=>{
 vi.stubEnv('VITE_PUBLIC_DEMO','true');render(<App/>);
 expect(screen.getByLabelText('npm package')).toBeTruthy();
 expect(screen.queryByText('Monitoring & history')).toBeNull();
 expect(screen.queryByText('Processing health')).toBeNull();
 expect(screen.getByText(/Public demo:/)).toBeTruthy();
});
it('does not offer controlled failures in public job operations',()=>{
 vi.stubEnv('VITE_PUBLIC_DEMO','true');vi.stubGlobal('fetch',vi.fn(async()=>({ok:true,json:async()=>({jobs:[],counts:{},entries:[]})})));
 render(<OperationsDashboard/>);
 expect(screen.queryByRole('button',{name:/Retry twice/i})).toBeNull();
 expect(screen.queryByRole('button',{name:/Permanent fail/i})).toBeNull();
 expect(screen.getByRole('button',{name:'Audit dependencies'})).toBeTruthy();
});
