import React from 'react';
import { createRoot } from 'react-dom/client';
import { Home } from './pages/Home.jsx';

const mount = document.getElementById('toklib-root');
if (mount) {
  createRoot(mount).render(React.createElement(Home));
}
