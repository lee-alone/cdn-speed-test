import '@fontsource/ibm-plex-mono/latin-400.css';
import '@fontsource/ibm-plex-mono/latin-500.css';
import '@fontsource/ibm-plex-mono/latin-600.css';
import './styles/global.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { DialogsProvider } from './hooks/useDialogs';

const container = document.getElementById('root');
if (!container) throw new Error('找不到挂载节点 #root');

createRoot(container).render(
    <StrictMode>
        <DialogsProvider>
            <App />
        </DialogsProvider>
    </StrictMode>,
);
